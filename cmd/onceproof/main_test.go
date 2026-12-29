//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const child = "ONCEPROOF_CLI_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(child) == "1" {
		main()
	}
	os.Exit(m.Run())
}

const fixture = `package checkout

import (
	"io"
	"net"
	"os"
	"testing"
)

func TestReplay(t *testing.T) {
	if os.Getenv("ONCEPROOF_EVENTS") != "v1" || os.Getenv("GOTOOLCHAIN") != "local" {
		t.Fatal("wrong environment")
	}
	t.Run("normal run", func(t *testing.T) { t.Attr("onceproof.v1.phase", "baseline") })
	t.Attr("onceproof.v1.replays", "1")
	t.Run("crash after capture", func(t *testing.T) {
		t.Attr("onceproof.v1.phase", "after_work")
		t.Log("private ledger")
		switch os.Getenv("TEST_BROKER") {
		case "repeat":
			t.Attr("onceproof.v1.issue", "extra_effect")
			t.Error("charged twice")
		case "skip":
			t.Skip("unreachable")
		case "hold":
			c, err := net.Dial("unix", "ready")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			_, _ = io.Copy(io.Discard, c)
		}
	})
}

func TestLookalike(t *testing.T) {
	t.Run("normal run", func(*testing.T) {})
	t.Run("crash after capture", func(*testing.T) {})
}
`

func checkout(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "-skip=TestReplay/crash_after_capture")
	t.Setenv("GOENV", filepath.Join(dir, "goenv"))
	t.Setenv("ONCEPROOF_EVENTS", "off")
	t.Setenv("TEST_BROKER", "")
	for name, body := range map[string]string{
		"go.mod":          "module shop.local/billing\n\ngo 1.25\n",
		"goenv":           "GOFLAGS=-skip=TestReplay\n",
		"billing_test.go": fixture,
	} {
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"Test.*"}, {"TestA", "TestB"}, {"TestA/charge"}, {"-json", "-require", "", "TestA"}, {"-timeout=0s", "TestA"}, {"-nope"}, {"-h"}} {
		var out, diagnostic bytes.Buffer
		want := 2
		if len(args) == 1 && args[0] == "-h" {
			want = 0
		}

		got := command(args, &out, &diagnostic)

		if got != want || out.Len() != 0 || !strings.Contains(diagnostic.String(), "Usage:") {
			t.Fatalf("%q exited %d with stdout %q, stderr %q", args, got, &out, &diagnostic)
		}
	}
}

func TestProof(t *testing.T) {
	checkout(t)
	for _, tc := range []struct {
		test, mode, required, status, detail string
		want                                 int
	}{
		{parent, "", "crash_after_capture", "pass", "after_work", 0},
		{parent, "repeat", "", "fail", "extra_effect", 1},
		{parent, "skip", "", "incomplete", "skip", 2},
		{"TestMissing", "", "", "incomplete", "no matching parent", 2},
		{"TestLookalike", "", "", "incomplete", "no onceproof", 2},
	} {
		t.Run(tc.mode+"-"+tc.test, func(t *testing.T) {
			t.Setenv("TEST_BROKER", tc.mode)
			args := []string{"-json"}
			if tc.required != "" {
				args = append(args, "-require", tc.required)
			}
			var out bytes.Buffer

			got := command(append(args, tc.test), &out, io.Discard)

			var s summary
			if err := json.Unmarshal(out.Bytes(), &s); err != nil || got != tc.want || s.Status != tc.status || s.Package != "shop.local/billing" {
				t.Fatalf("exit %d, JSON error %v, got %s", got, err, &out)
			}
			if !strings.Contains(out.String(), tc.detail) || !strings.Contains(s.Rerun, "'^"+tc.test+"$'") {
				t.Fatalf("missing %q or parent rerun in %s", tc.detail, &out)
			}
			if strings.Contains(out.String(), "private ledger") || strings.Contains(out.String(), "charged twice") {
				t.Fatalf("leaked test output: %s", &out)
			}
		})
	}
}

func TestClosedOutput(t *testing.T) {
	checkout(t)
	r, w := io.Pipe()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}

	code := command([]string{"-json", parent}, w, io.Discard)

	if code != 2 {
		t.Fatalf("exit %d despite failing to deliver the verdict", code)
	}
}

func TestBuildError(t *testing.T) {
	checkout(t)
	if err := os.WriteFile("bad.go", []byte("package checkout\nvar _ = privateSymbol\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer

	got := command([]string{parent}, &out, io.Discard)

	if got != 2 || !strings.Contains(out.String(), "build_error") || !strings.Contains(out.String(), "go test") || strings.Contains(out.String(), "privateSymbol") {
		t.Fatalf("exit %d: %s", got, &out)
	}
}

func TestUnavailableTools(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var out bytes.Buffer

	got := command([]string{parent}, &out, io.Discard)

	if got != 2 || !strings.Contains(out.String(), "could not run go test") {
		t.Fatalf("exit %d: %s", got, &out)
	}
}

func closeResource(t *testing.T, sock io.Closer) {
	t.Helper()
	if err := sock.Close(); err != nil {
		t.Error(err)
	}
}

func TestGroupCleanup(t *testing.T) {
	checkout(t)
	t.Setenv("TEST_BROKER", "hold")
	for _, tc := range []struct {
		name   string
		sig    syscall.Signal
		code   int
		status string
	}{
		{"interrupt", syscall.SIGINT, 130, "interrupted"},
		{"terminate", syscall.SIGTERM, 143, "interrupted"},
		{"deadline", 0, 124, "timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The test binary holds the socket until its process exits.
			listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: "ready", Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer closeResource(t, listener)
			if err := listener.SetDeadline(time.Now().Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			timeout := "75s"
			if tc.sig == 0 {
				timeout = "5s"
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-json", "-timeout", timeout, parent)
			cmd.Env = append(os.Environ(), child+"=1")
			cmd.WaitDelay = time.Second
			var out bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			conn, err := listener.AcceptUnix()
			if err != nil {
				t.Fatal(err)
			}
			defer closeResource(t, conn)

			if tc.sig != 0 {
				if err := cmd.Process.Signal(tc.sig); err != nil {
					t.Fatal(err)
				}
			}
			err = cmd.Wait()

			var exit *exec.ExitError
			var s summary
			if !errors.As(err, &exit) || exit.ExitCode() != tc.code || json.Unmarshal(out.Bytes(), &s) != nil || s.Status != tc.status {
				t.Fatalf("exit %v: %s", err, &out)
			}
			if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			var buf [1]byte
			if _, err := conn.Read(buf[:]); err != io.EOF {
				t.Fatalf("worker still holds the socket: %v", err)
			}
		})
	}
}

func TestClosedStdout(t *testing.T) {
	checkout(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer closeResource(t, writer)
	closeResource(t, reader)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-json", parent)
	cmd.Env = append(os.Environ(), child+"=1")
	cmd.Stdout = writer
	cmd.Stderr = os.Stderr

	err = cmd.Run()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("closed stdout: got %v, want exit 2", err)
	}
}

func TestStrictDeliveryEvidence(t *testing.T) {
	t.Chdir("../..")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	const response = "crash_after_response_1"
	for _, tc := range []struct {
		mode, status string
		exit         int
		issues       []string
	}{
		{"safe", "pass", 0, nil},
		{"lost", "fail", 1, []string{"missing_effect", "state_drift"}},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("ONCEPROOF_STRICT", tc.mode)
			var out bytes.Buffer
			var s summary

			code := command([]string{"-json", "-require", response, "TestStrictDeliveries"}, &out, io.Discard)

			if err := json.Unmarshal(out.Bytes(), &s); err != nil || code != tc.exit || s.Status != tc.status || s.Planned != 2 {
				t.Fatalf("exit %d, decode %v: %s", code, err, &out)
			}
			c := s.Cases[response]
			if c == nil || c.Status != tc.status || c.Phase != "after_response" || !slices.Equal(c.Issues, tc.issues) || strings.Contains(out.String(), "private-balance") {
				t.Fatalf("unexpected evidence: %s", &out)
			}
		})
	}
}

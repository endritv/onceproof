//go:build unix

package onceproof

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/endritv/onceproof/internal/probe"
)

func brokerLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(data)
}

// Close the file after acceptance so a replacement process can observe the
// publish even when the first process dies before acknowledging the row.
func relayEvent(t *testing.T, path string, keyed bool, published func()) error {
	log := brokerLog(t, path)
	if strings.HasSuffix(log, "ack\n") {
		return nil
	}
	log += "publish\n"
	if !keyed || !strings.Contains(log, "evt-42\n") {
		log += "evt-42\n"
	}
	if err := os.WriteFile(path, []byte(log), 0o600); err != nil {
		return err
	}
	published()
	return os.WriteFile(path, []byte(log+"ack\n"), 0o600)
}

func TestBoundaryWorker(t *testing.T) {
	path := os.Getenv("ONCEPROOF_PUBLISH_LOG")
	if path == "" || os.Getenv("ONCEPROOF_PUBLISH_PARENT") != strconv.Itoa(os.Getppid()) {
		t.Skip("only runs as a child of TestKilledWorker")
	}
	err := relayEvent(t, path, os.Getenv("ONCEPROOF_KEYED") == "yes", func() {
		if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		select {}
	})
	t.Fatalf("worker survived: %v", err)
}

func TestKilledWorker(t *testing.T) {
	const accepted = "publish\nevt-42\n"
	for _, test := range []struct {
		keyed, want string
		reports     []string
	}{
		{"no", accepted + accepted + "ack\n", []string{"boundary published 1: broker events 1 2"}},
		{"yes", accepted + "publish\nack\n", nil},
	} {
		t.Run("keyed="+test.keyed, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "broker")
			keyed := test.keyed == "yes"
			out, err := probe.Process(t, 10*time.Second, "^TestBoundaryWorker$", []string{
				"ONCEPROOF_PUBLISH_PARENT=" + strconv.Itoa(os.Getpid()),
				"ONCEPROOF_PUBLISH_LOG=" + path, "ONCEPROOF_KEYED=" + test.keyed,
			})
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("expected SIGKILL, got %v\n%s", err, out)
			}
			if got := brokerLog(t, path); got != accepted {
				t.Fatalf("killed worker left %q, want %q", got, accepted)
			}
			if err := relayEvent(t, path, keyed, func() {}); err != nil {
				t.Fatal(err)
			}
			real := brokerLog(t, path)
			if real != test.want {
				t.Fatalf("redelivery left %q, want %q", real, test.want)
			}

			var simulated []string
			got := reports(t, func(t *testing.T, run *Run) func(context.Context) error {
				path := filepath.Join(t.TempDir(), "broker")
				published := run.Boundary("published")
				run.Count("broker events", func() int { return strings.Count(brokerLog(t, path), "evt-42\n") })
				t.Cleanup(func() { simulated = append(simulated, brokerLog(t, path)) })
				return func(context.Context) error { return relayEvent(t, path, keyed, published) }
			})

			if want := []string{accepted + "ack\n", accepted + "ack\n", real}; !slices.Equal(simulated, want) {
				t.Errorf("simulated logs %q, want %q", simulated, want)
			}
			if !slices.Equal(got, test.reports) {
				t.Errorf("duplicate reports %q, want %q", got, test.reports)
			}
		})
	}
}

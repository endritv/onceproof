//go:build unix

// Command onceproof checks the replay evidence from one Go test.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

func main() {
	os.Exit(command(os.Args[1:], os.Stdout, os.Stderr))
}

var (
	parentName = regexp.MustCompile(`^Test([A-Z0-9_][A-Za-z0-9_]*)?$`)
	childName  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.#-]*$`)
)

func command(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("onceproof", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "Usage: onceproof [flags] TestParent (runs go test in the current package)")
		flags.PrintDefaults()
	}
	deadline := flags.Duration("timeout", 2*time.Minute, "time limit including the build")
	asJSON := flags.Bool("json", false, "emit one JSON object")
	var required string
	flags.Func("require", "require this exact replay within the full parent", func(child string) error {
		if required != "" || !childName.MatchString(child) {
			return fmt.Errorf("expected one child name")
		}
		required = child
		return nil
	})
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 || !parentName.MatchString(flags.Arg(0)) || *deadline <= 0 {
		flags.Usage()
		return 2
	}

	s := summary{Test: flags.Arg(0)}
	code := s.run(*deadline, required)
	broken := make(chan os.Signal, 1)
	signal.Notify(broken, syscall.SIGPIPE)
	defer signal.Stop(broken)
	if err := s.write(stdout, *asJSON); err != nil {
		return 2
	}
	return code
}

func (s *summary) write(w io.Writer, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(w).Encode(s)
	}
	var out bytes.Buffer
	fmt.Fprintln(&out, s.Status, strings.TrimSpace(s.Test+" "+s.Reason))
	for _, name := range slices.Sorted(maps.Keys(s.Cases)) {
		c := s.Cases[name]
		fmt.Fprintf(&out, "  %-5s %s\n", c.Status, strings.Join(append([]string{name}, c.Issues...), " "))
	}
	if s.Status != "pass" {
		fmt.Fprintln(&out, s.Rerun)
	}
	_, err := out.WriteTo(w)
	return err
}

const limit = 4 << 20

type capture []byte

func (b *capture) Write(p []byte) (int, error) {
	// Keep draining stdout so a noisy child can't block on a full pipe.
	*b = append(*b, p[:min(len(p), limit+1-len(*b))]...)
	return len(p), nil
}

func (s *summary) run(deadline time.Duration, required string) int {
	pattern := "^" + s.Test + "$"
	s.Rerun = "GOFLAGS=' ' GOTOOLCHAIN=local ONCEPROOF_EVENTS=v1 go test -count=1 -mod=readonly -run '" + pattern + "' -v ."
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "test", "-json", "-mod=readonly", "-count=1", "-run", pattern, ".")
	// An empty GOFLAGS falls back to the user's saved filters.
	cmd.Env = append(os.Environ(), "GOFLAGS= ", "GOTOOLCHAIN=local", "ONCEPROOF_EVENTS=v1")
	// Stopping go alone can leave the test binary running.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	var raw capture
	cmd.Stdout = &raw
	done := make(chan error, 1)
	go func() { done <- cmd.Run() }()
	select {
	case sig := <-signals:
		cancel()
		<-done
		return s.finish("interrupted", "command cancelled", 128+int(sig.(syscall.Signal)))
	case err := <-done:
		if ctx.Err() != nil {
			return s.finish("timeout", "command exceeded deadline", 124)
		}
		if cmd.ProcessState == nil || err != nil && cmd.ProcessState.Success() {
			return s.finish("incomplete", "could not run go test to completion", 2)
		}
		return s.evaluate(raw, cmd.ProcessState.ExitCode(), required)
	}
}

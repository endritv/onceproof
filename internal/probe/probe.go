// Package probe runs individual tests in the current instrumented test binary.
package probe

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Run accepts only a completed test run. A child may print the expected
// assertion and then hang, panic or fail while writing its coverage report.
func Run(t *testing.T, limit time.Duration, pattern, setting string, extra ...string) (string, error) {
	t.Helper()
	out, err := Process(t, limit, pattern, []string{setting}, extra...)

	var exit *exec.ExitError
	passed := err == nil && strings.Contains(out, "\nPASS\n")
	failed := errors.As(err, &exit) && exit.ExitCode() == 1 &&
		strings.Contains(out, "--- FAIL: ") && strings.Contains(out, "\nFAIL\n")
	if (!passed && !failed) || !strings.Contains(out, "=== RUN") {
		t.Fatalf("incomplete or abnormal test run %s (%v)\n%s", pattern, err, out)
	}
	return out, err
}

// Process allows intentional panics and killed workers. Callers must check
// the exact exit status or signal. A kill by the watchdog always fails.
func Process(t *testing.T, limit time.Duration, pattern string, env []string, extra ...string) (string, error) {
	t.Helper()
	// Leave time for the child's stack dump, then for pipe cleanup and the
	// parent's failure report, even with a short or nearly spent -timeout.
	grace := 2 * time.Second
	if deadline, ok := t.Deadline(); ok {
		remaining := time.Until(deadline)
		limit = min(limit, remaining/2)
		grace = min(grace, remaining/4)
	}
	ctx, cancel := context.WithTimeout(t.Context(), limit+grace)
	defer cancel()

	args := []string{"-test.v", "-test.run=" + pattern, "-test.timeout=" + limit.String()}
	// Forward the directory provided by go test to collect the child's counters.
	if dir := os.Getenv("GOCOVERDIR"); testing.CoverMode() != "" && dir != "" {
		args = append(args, "-test.gocoverdir="+dir)
	}
	cmd := exec.CommandContext(ctx, os.Args[0], append(args, extra...)...)
	cmd.WaitDelay = grace / 2
	cmd.Env = append(os.Environ(), env...)

	output, err := cmd.CombinedOutput()
	out := string(output)
	if reason := problem(ctx.Err(), out); reason != "" {
		t.Fatalf("%s for %s (child budget %v, %v)\n%s", reason, pattern, limit, err, out)
	}
	return out, err
}

func problem(ctxErr error, out string) string {
	switch {
	case ctxErr != nil:
		return "probe watchdog: " + ctxErr.Error()
	case strings.Contains(out, "\npanic: test timed out"), strings.HasPrefix(out, "panic: test timed out"):
		return "child test timed out"
	case strings.Contains(out, "WARNING: DATA RACE"),
		strings.Contains(out, "error generating coverage report"),
		strings.Contains(out, "error setting GOCOVERDIR"):
		return "child race or coverage failure"
	}
	return ""
}

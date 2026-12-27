package onceproof

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Failures and skips must occur in an isolated test. Forward the directory
// provided by go test so it collects the child's own coverage counters too.
func runProbe(t *testing.T, pattern, setting string, extra ...string) (string, error) {
	t.Helper()
	args := []string{"-test.v", "-test.run=" + pattern}
	if dir := os.Getenv("GOCOVERDIR"); testing.CoverMode() != "" && dir != "" {
		args = append(args, "-test.gocoverdir="+dir)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], append(args, extra...)...)
	cmd.Env = append(os.Environ(), setting)

	out, err := cmd.CombinedOutput()
	output := string(out)
	// A failing assertion must not mask a broken runner or a data race.
	if cmd.ProcessState.ExitCode() < 0 || strings.Contains(output, "WARNING: DATA RACE") ||
		strings.Contains(output, "error generating coverage report") || strings.Contains(output, "error setting GOCOVERDIR") {
		t.Fatalf("test process failed unexpectedly: %v\n%s", err, output)
	}
	return output, err
}

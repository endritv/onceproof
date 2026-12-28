package probe

import (
	"os"
	"strings"
	"testing"
	"time"
)

const childPattern = "^TestRun$"
const childMode = "ONCEPROOF_PROBE="
const duplicate = "receipt   expected 1, got 2"

func TestRun(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_PROBE"); mode != "" {
		switch mode {
		case "pass":
			t.Log("one receipt")
		case "fail", "partial", "panic", "hang":
			// Even a complete failing subtest can precede a broken teardown.
			t.Run("replay", func(t *testing.T) { t.Error(duplicate) })
			switch mode {
			case "partial":
				os.Exit(1)
			case "panic":
				panic("unexpected failure")
			case "hang":
				select {}
			}
		case "guard partial", "guard panic", "timeout", "watchdog":
			child := strings.TrimPrefix(mode, "guard ")
			var flags []string
			if mode == "timeout" || mode == "watchdog" {
				child = "hang"
			}
			if mode == "watchdog" {
				// Simulate a binary whose own alarm cannot fire in time.
				flags = append(flags, "-test.timeout=1m")
			}

			out, err := Run(t, time.Second, childPattern, childMode+child, flags...)

			t.Fatalf("accepted an incomplete run (%v)\n%s", err, out)
		default:
			t.Fatalf("unknown probe mode %q", mode)
		}
		return
	}

	for _, tc := range []struct {
		mode, diagnostic, evidence string
	}{
		{"pass", "one receipt", "--- PASS: TestRun ("},
		{"fail", duplicate, "--- FAIL: TestRun/replay"},
		{"guard partial", "incomplete or abnormal test run", "(exit status 1)"},
		{"guard panic", "incomplete or abnormal test run", "panic: unexpected failure"},
		{"timeout", "child test timed out", "panic: test timed out after 1s"},
		{"watchdog", "probe watchdog: context deadline exceeded", "child budget 1s"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			out, err := Run(t, 10*time.Second, childPattern, childMode+tc.mode)

			if (err == nil) != (tc.mode == "pass") || !strings.Contains(out, tc.diagnostic) ||
				strings.Contains(out, "accepted an incomplete run") {
				t.Fatalf("expected %q, got %v\n%s", tc.diagnostic, err, out)
			}
			if tc.mode != "pass" && (!strings.Contains(out, duplicate) ||
				!strings.Contains(out, "=== RUN   TestRun/replay")) {
				t.Fatalf("lost the child's initial diagnostic\n%s", out)
			}
			if !strings.Contains(out, tc.evidence) {
				t.Fatalf("missing %q in child output\n%s", tc.evidence, out)
			}
		})
	}
}

func TestRunnerDiagnostics(t *testing.T) {
	for _, warning := range []string{"WARNING: DATA RACE", "error generating coverage report", "error setting GOCOVERDIR"} {
		out := duplicate + "\nFAIL\n" + warning
		if got := problem(nil, out); got != "child race or coverage failure" {
			t.Errorf("diagnostic for %q = %q", warning, got)
		}
	}
}

package onceproof

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Go applies -run and -skip to each T.Run separately. Use a child process
// to exercise the same filters as a developer rerunning a failed subtest.
func TestFilteredCrashChecks(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_FILTER_CASE"); mode != "" {
		Func(t, func(t *testing.T, run *Run) func(context.Context) error {
			if mode == "skip" {
				t.Skip("fixture unavailable")
			}
			key := "order-1"
			if mode == "unsafe" {
				key = ""
			}
			return func(ctx context.Context) error {
				for _, path := range []string{"/reserve", "/charge"} {
					if _, err := post(ctx, run.Client, "https://pay.test"+path, key); err != nil {
						return err
					}
				}
				return nil
			}
		})
		return
	}

	for _, test := range []struct {
		name, mode, run, skip string
		want                  []string
	}{
		{"selected crash", "safe", "/^crash_after_response_1$", "", []string{
			"--- SKIP: TestFilteredCrashChecks", "the normal run", "Run TestFilteredCrashChecks without subtest filters",
		}},
		{"skipped fixture", "skip", "", "", []string{
			"--- SKIP: TestFilteredCrashChecks", "fixture unavailable", "the normal run",
		}},
		{"skipped first response", "safe", "", "^TestFilteredCrashChecks$/^crash_after_response_1$", []string{
			"--- SKIP: TestFilteredCrashChecks/crash_after_response_2", "earlier response", "Run TestFilteredCrashChecks without subtest filters",
		}},
		{"all responses", "safe", "", "", []string{
			"--- PASS: TestFilteredCrashChecks/crash_after_response_1", "--- PASS: TestFilteredCrashChecks/crash_after_response_2",
		}},
		{"duplicate", "unsafe", "", "", []string{
			"--- FAIL: TestFilteredCrashChecks/crash_after_the_function", "POST https://pay.test/charge   expected 1, got 2",
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^TestFilteredCrashChecks$"+test.run, "-test.skip="+test.skip)
			cmd.Env = append(os.Environ(), "ONCEPROOF_FILTER_CASE="+test.mode)
			out, err := cmd.CombinedOutput()
			if (err != nil) != (test.mode == "unsafe") || strings.Contains(string(out), "panic:") {
				t.Fatalf("unexpected result %v\n%s", err, out)
			}
			for _, want := range test.want {
				if !strings.Contains(string(out), want) {
					t.Fatalf("missing %q in output\n%s", want, out)
				}
			}
		})
	}
}

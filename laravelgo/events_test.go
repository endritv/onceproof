package laravelgo

import (
	"strings"
	"testing"
)

func TestLaravelEvents(t *testing.T) {
	t.Setenv("ONCEPROOF_EVENTS", "v1")
	for _, tc := range []struct {
		name, parent, setting string
		fail                  bool
		want                  []string
	}{
		{"not retryable", "TestJobFailsTheTest", "ONCEPROOF_SCENARIO=one try", false, []string{
			"Laravel doesn't run this job again", "TestJobFailsTheTest onceproof.v1.replays 0",
		}},
		{"duplicate charge", "TestJobFailsTheTest", "ONCEPROOF_SCENARIO=no key", true, []string{
			"POST https://pay.test/charges   expected 1, got 2",
			"TestJobFailsTheTest onceproof.v1.replays 2",
			"TestJobFailsTheTest/crash_after_the_job onceproof.v1.issue extra_effect",
		}},
		{"double debit", "TestCheckBalance", "ONCEPROOF_BALANCE=workflow", true, []string{
			"balance is 80, want 90",
			"TestCheckBalance onceproof.v1.replays 1",
			"TestCheckBalance/crash_after_debit onceproof.v1.issue check_failed",
		}},
		{"resumed workflow", "TestStrictLaravel", "ONCEPROOF_STRICT_LARAVEL=workflow resume", false, []string{
			"--- PASS: TestStrictLaravel/crash_after_response_2",
			"TestStrictLaravel onceproof.v1.replays 3",
			"TestStrictLaravel/crash_after_collect onceproof.v1.phase after_work",
			"TestStrictLaravel/crash_after_response_2 onceproof.v1.phase after_response",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runProbe(t, "^"+tc.parent+"$", tc.setting)

			if (err != nil) != tc.fail || strings.Contains(out, " onceproof.v1.issue ") != tc.fail {
				t.Fatalf("unexpected outcome %v\n%s", err, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q\n%s", want, out)
				}
			}
		})
	}
}

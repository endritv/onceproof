package onceproof

import (
	"slices"
	"strings"
	"testing"
)

func TestReplayEvents(t *testing.T) {
	const (
		baseline    = "/normal_run onceproof.v1.phase baseline"
		work        = "/crash_after_the_function onceproof.v1.phase after_work"
		reply       = "/crash_after_response_1 onceproof.v1.phase after_response"
		pair        = "/concurrent_deliveries onceproof.v1.phase concurrent"
		unreachable = "/crash_after_response_1 onceproof.v1.issue unreachable_response"
	)

	for _, tc := range []struct {
		name, parent, setting, skip string
		fail                        bool
		diagnostic                  string
		attrs                       []string
	}{
		{
			"allowed retry", "TestStrictDeliveries", "ONCEPROOF_STRICT=safe", "", false,
			"--- PASS: TestStrictDeliveries/crash_after_response_1",
			[]string{" onceproof.v1.replays 2", baseline, work, reply},
		},
		{
			"last response filtered", "TestFilteredCrashChecks", "ONCEPROOF_FILTER_CASE=safe", "/^crash_after_response_2$", false,
			"--- PASS: TestFilteredCrashChecks/crash_after_response_1",
			[]string{" onceproof.v1.replays 3", baseline, work, reply},
		},
		{
			"strict filter", "TestStrictDeliveries", "ONCEPROOF_STRICT=safe", "/^crash_after_response_1$", true,
			"skipped or filtered out",
			[]string{" onceproof.v1.replays 2", baseline, work},
		},
		{
			"skipped reply", "TestFuncFailsTheTest", "ONCEPROOF_SETUP=own goroutine", "", false,
			"--- SKIP: TestFuncFailsTheTest/crash_after_response_1",
			[]string{" onceproof.v1.replays 2", baseline, work, reply, unreachable},
		},
		{
			"strict unreachable reply", "TestStrictDeliveries", "ONCEPROOF_STRICT=async", "", true,
			"--- FAIL: TestStrictDeliveries/crash_after_response_1",
			[]string{" onceproof.v1.replays 2", baseline, work, reply, unreachable},
		},
		{
			"missing receipt", "TestStrictDeliveries", "ONCEPROOF_STRICT=lost", "", true,
			"SDK receipt   expected 1, got 0",
			[]string{" onceproof.v1.replays 2", baseline, work, reply,
				"/crash_after_the_function onceproof.v1.issue state_drift",
				"/crash_after_response_1 onceproof.v1.issue missing_effect",
				"/crash_after_response_1 onceproof.v1.issue state_drift"},
		},
		{
			"duplicate charge", "TestFuncFailsTheTest", "ONCEPROOF_SETUP=unsafe", "", true,
			"POST https://pay.test/charges   expected 1, got 2",
			[]string{" onceproof.v1.replays 2", baseline, work, reply,
				"/crash_after_the_function onceproof.v1.issue extra_effect"},
		},
		{
			"unfinished order", "TestCheckIncompleteOrder", "ONCEPROOF_PARTIAL=1", "", true,
			`Check("confirmation"): order still pending`,
			[]string{" onceproof.v1.replays 2", baseline, work, reply,
				"/crash_after_response_1 onceproof.v1.issue check_failed"},
		},
		{
			"two deliveries", "TestConcurrentFailures", "ONCEPROOF_CONCURRENT_CASE=unsafe", "", true,
			`Check("balance"): double debit`,
			[]string{" onceproof.v1.replays 1", baseline, pair,
				"/concurrent_deliveries onceproof.v1.issue extra_effect",
				"/concurrent_deliveries onceproof.v1.issue check_failed"},
		},
		{
			"setup failure", "TestFuncFailsTheTest", "ONCEPROOF_SETUP=no function", "", true,
			"setup returned no function", []string{baseline},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ONCEPROOF_EVENTS", "v1")
			var flags []string
			if tc.skip != "" {
				flags = append(flags, "-test.skip=^"+tc.parent+"$"+tc.skip)
			}

			out, err := runProbe(t, "^"+tc.parent+"$", tc.setting, flags...)

			if (err != nil) != tc.fail || !strings.Contains(out, tc.diagnostic) || strings.Contains(out, "private-balance") {
				t.Fatalf("unexpected outcome %v\n%s", err, out)
			}
			var got []string
			for line := range strings.Lines(out) {
				if strings.HasPrefix(line, "=== ATTR") {
					got = append(got, strings.TrimPrefix(strings.TrimSpace(line), "=== ATTR  "+tc.parent))
				}
			}
			slices.Sort(got)
			slices.Sort(tc.attrs)
			if !slices.Equal(got, tc.attrs) {
				t.Errorf("got attributes %q, want %q\n%s", got, tc.attrs, out)
			}
		})
	}
}

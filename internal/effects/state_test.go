package effects

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestSnapshotReader(t *testing.T) {
	read := func() (string, error) { return "paid", nil }
	for _, tc := range []struct {
		name     string
		register func(*Snapshots)
		problem  string
	}{
		{"complete", func(s *Snapshots) { s.Add("status", read) }, ""},
		{"duplicate", func(s *Snapshots) { s.Add("status", read); s.Add("status", read) }, "registered twice"},
		{"nil", func(s *Snapshots) { s.Add("status", nil) }, "needs a name and a reader"},
		{"error", func(s *Snapshots) {
			s.Add("status", func() (string, error) { return "", errors.New("database offline") })
		}, "database offline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s Snapshots
			tc.register(&s)
			got, err := s.Read()
			if tc.problem == "" {
				if err != nil || got["status"] != "paid" {
					t.Fatalf("got %v, %v", got, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("got %v, want %q", err, tc.problem)
			}
		})
	}
}

func TestReplayComparisonReportsOnlyRelevantDifferences(t *testing.T) {
	if os.Getenv("ONCEPROOF_COMPARE") == "1" {
		CheckState(t,
			map[string]string{"balance": "private-before", "invoice": "private-missing", "status": "paid"},
			map[string]string{"balance": "private-after", "tax": "private-new", "status": "paid"})
		CheckMissing(t,
			map[string]int{"debit": 2, "archive": 0, "receipt": 1, "refund": 1},
			map[string]int{"debit": 1, "archive": -1, "receipt": 2})
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.v", "-test.run=^TestReplayComparisonReportsOnlyRelevantDifferences$", "-test.gocoverdir="+os.Getenv("GOCOVERDIR"))
	cmd.Env = append(os.Environ(), "ONCEPROOF_COMPARE=1")

	output, err := cmd.CombinedOutput()

	out := string(output)
	if cmd.ProcessState.ExitCode() != 1 || !strings.Contains(out, "--- FAIL: TestReplayComparisonReportsOnlyRelevantDifferences") ||
		strings.Contains(out, "WARNING: DATA RACE") || strings.Contains(out, "error generating coverage report") ||
		strings.Contains(out, "private-") || strings.Contains(out, "panic:") {
		t.Fatalf("expected a failure that keeps the snapshot values private, got %v\n%s", err, out)
	}
	if strings.Count(out, "onceproof:") != 5 {
		t.Errorf("expected only the three snapshot and two missing effect errors\n%s", out)
	}
	for _, want := range []string{
		`Snapshot("balance") differs from the normal run`,
		`Snapshot("invoice") missing from replay setup`,
		`Snapshot("tax") missing from normal setup`,
		"debit   expected 2, got 1",
		"refund   expected 1, got 0",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in output\n%s", want, out)
		}
	}
}

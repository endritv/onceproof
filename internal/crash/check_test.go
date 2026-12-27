package crash

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/endritv/onceproof/internal/effects"
)

const capture = "POST https://pay.test/capture"

func TestCheckReportsOnlyNewDuplicatesAtEachCrashPoint(t *testing.T) {
	var events []string
	start := func(t *testing.T, at Point) (Run, error) {
		worker := newWorker()
		worker.Start(at.Turns)
		did := map[string]int{"debit": 1, "receipt": 1}
		stage := "baseline"
		if deliver(func() { worker.Responded(capture) }) {
			stage = "reply"
			did["debit"]++
			did["receipt"]++
		} else if at.After != "" {
			stage = at.After
			did["debit"]++
		}
		t.Cleanup(func() { events = append(events, "closed "+stage) })
		return Run{Worker: worker, Work: []string{"checkout"}, Did: did}, nil
	}
	report := func(t *testing.T, point string, repeats []effects.Repeat) {
		for _, repeat := range repeats {
			if repeat.Want != 1 || repeat.Got != 2 {
				t.Errorf("incorrect counts at %s: %+v", point, repeat)
			}
			events = append(events, point+": "+repeat.Effect)
		}
	}

	Check(t, "step %s", start, report)

	want := []string{
		"closed baseline",
		"step checkout: debit", "closed checkout",
		"the response to " + capture + ": receipt", "closed reply",
	}
	if !slices.Equal(events, want) {
		t.Errorf("got %q, want %q", events, want)
	}
}

func TestReplayDiagnostics(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_REPLAY"); mode != "" {
		CheckRuns(t, "step %s", strings.HasPrefix(mode, "strict"), func(t *testing.T, at Point) (Run, error) {
			worker := newWorker()
			worker.Start(at.Turns)
			run := Run{Worker: worker, Work: []string{"checkout"}}
			if at == (Point{}) {
				switch mode {
				case "no fixture":
					t.Skip("checkout unavailable")
				case "storage failure":
					return Run{}, errors.New("cannot load basket")
				case "no effects":
					return run, nil
				}
				worker.Responded(capture)
				worker.Responded("POST https://pay.test/receipt")
			}
			if at.Turns != nil {
				t.Log("starting a response replay")
				switch mode {
				case "skipped", "strict skipped":
					t.Skip("fixture unavailable on replay")
				case "async", "strict async":
					// The child goroutine has no crash recovery frame.
					done := make(chan struct{})
					go func() {
						defer close(done)
						worker.Responded(capture)
					}()
					<-done
					deliver(func() { worker.Responded("POST https://pay.test/receipt") })
				}
			}
			return run, nil
		}, func(t *testing.T, _ string, _ []effects.Repeat) { t.Fatal("unexpected duplicate") })
		return
	}

	for _, tc := range []struct {
		mode    string
		fails   bool
		replays int
		want    []string
	}{
		{"no fixture", false, 0, []string{"--- SKIP: TestReplayDiagnostics (", "the normal run was skipped or filtered out"}},
		{"storage failure", true, 0, []string{"--- FAIL: TestReplayDiagnostics/normal_run", "cannot load basket"}},
		{"no effects", false, 0, []string{"saw no work that a crash could repeat in step checkout", "--- PASS: TestReplayDiagnostics/crash_after_checkout"}},
		{"skipped", false, 1, []string{"--- SKIP: TestReplayDiagnostics/crash_after_response_2", "an earlier response was skipped"}},
		{"strict skipped", true, 1, []string{`"crash after response 1" was skipped`, `cannot verify "crash after response 2"`}},
		{"async", false, 2, []string{"--- SKIP: TestReplayDiagnostics/crash_after_response_1", "--- PASS: TestReplayDiagnostics/crash_after_response_2"}},
		{"strict async", true, 2, []string{"can't crash after the response to " + capture + " from a separate goroutine", "--- PASS: TestReplayDiagnostics/crash_after_response_2"}},
		{"missing request", true, 1, []string{"doesn't send the same requests in every run", "--- SKIP: TestReplayDiagnostics/crash_after_response_2"}},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.v", "-test.run=^TestReplayDiagnostics$", "-test.gocoverdir="+os.Getenv("GOCOVERDIR"))
			cmd.Env = append(os.Environ(), "ONCEPROOF_REPLAY="+tc.mode)

			output, err := cmd.CombinedOutput()

			out := string(output)
			wantExit := 0
			if tc.fails {
				wantExit = 1
			}
			if cmd.ProcessState.ExitCode() != wantExit || strings.Count(out, "starting a response replay") != tc.replays ||
				strings.Contains(out, "panic:") || strings.Contains(out, "WARNING: DATA RACE") || strings.Contains(out, "error generating coverage report") {
				t.Fatalf("unexpected replay outcome %v\n%s", err, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q in output\n%s", want, out)
				}
			}
		})
	}
}

package onceproof

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/endritv/onceproof/internal/crash"
)

func TestBoundaryDiagnostics(t *testing.T) {
	if scenario := os.Getenv("ONCEPROOF_BOUNDARY"); scenario != "" {
		check := StrictFunc
		switch scenario {
		case "concurrent":
			check = Concurrent
		case "strict concurrent":
			check = StrictConcurrent
		case "normal duplicate":
			check = Func
		}
		check(t, func(t *testing.T, run *Run) func(context.Context) error {
			return publishScenario(t, run, scenario)
		})
		return
	}

	const hit = "/crash_after_boundary_publish_1"
	const normal = "/normal_run"
	for _, test := range []struct {
		scenario, subtest, cause string
	}{
		{"seed only", normal, "Boundary alone observes no effects"},
		{"background setup", normal, "register Boundary in setup on the setup goroutine"},
		{"whitespace", normal, `invalid Boundary name " "`},
		{"skipped", "", `"crash after boundary publish 1" was skipped or filtered out`},
		{"unmeasured", normal, "Boundary alone observes no effects"},
		{"missing receipt", hit, "receipts   expected 1, got 0"},
		{"unused", normal, `Boundary("publish") was never reached in the normal run`},
		{"blank", normal, `invalid Boundary name ""`},
		{"separator", normal, `invalid Boundary name "broker/publish"`},
		{"duplicate name", normal, `Boundary("publish") was registered twice`},
		{"late", normal, "register Boundary in setup"},
		{"concurrent", normal, "Boundary requires Func or StrictFunc"},
		{"strict concurrent", normal, "Boundary requires Func or StrictFunc"},
		{"background", hit, `Boundary("publish") must run on the handler goroutine`},
		{"unreachable", hit, "did not reach boundary publish 1 on the first delivery"},
		{"recovered", hit, "recovered from the simulated crash after boundary publish 1"},
		{"changed registration", hit, "boundary registrations changed: got [extra publish], normal run [publish]"},
		{"changed order", hit, "boundary sequence changed: got [boundary publish 1], normal run [boundary save 1 boundary publish 1]"},
		{"filtered", "", `"crash after boundary publish 1" was skipped or filtered out`},
		{"normal duplicate", hit, "broker events   expected 1, got 2"},
		{"strict duplicate", hit, "broker events   expected 1, got 2"},
	} {
		t.Run(test.scenario, func(t *testing.T) {
			var flags []string
			if test.scenario == "filtered" {
				flags = append(flags, "-test.skip=^TestBoundaryDiagnostics$/^crash_after_boundary_publish_1$")
			}

			out, err := runProbe(t, "^TestBoundaryDiagnostics$", "ONCEPROOF_BOUNDARY="+test.scenario, flags...)

			failed := "--- FAIL: TestBoundaryDiagnostics" + test.subtest + " ("
			if err == nil || !strings.Contains(out, failed) || !strings.Contains(out, test.cause) || strings.Contains(out, "panic:") {
				t.Fatalf("want %q with %q, got %v\n%s", failed, test.cause, err, out)
			}
			if test.subtest != normal && !strings.Contains(out, "--- PASS: TestBoundaryDiagnostics/crash_after_the_function (") {
				t.Fatalf("the completed delivery should be safe to repeat\n%s", out)
			}
		})
	}
}

func publishScenario(t *testing.T, run *Run, scenario string) func(context.Context) error {
	publish := run.Boundary("publish")
	save := func() {}
	switch scenario {
	case "blank":
		run.Boundary("")
	case "whitespace":
		run.Boundary(" ")
	case "background setup":
		done := make(chan struct{})
		go func() {
			defer close(done)
			run.Boundary("async")
		}()
		<-done
	case "separator":
		run.Boundary("broker/publish")
	case "duplicate name":
		run.Boundary("publish")
	case "changed order":
		save = run.Boundary("save")
	}
	commits := 0
	sent := false
	receipts := 0
	if scenario == "missing receipt" {
		run.Count("receipts", func() int { return receipts })
	} else if scenario == "seed only" {
		if _, err := post(t.Context(), run.Client, charges, "seed"); err != nil {
			t.Fatal(err)
		}
	} else if scenario != "unmeasured" {
		run.Count("broker events", func() int { return commits })
	}
	inReplay := strings.HasSuffix(t.Name(), "/crash_after_boundary_publish_1")
	if inReplay && scenario == "changed registration" {
		run.Boundary("extra")
	}

	return func(context.Context) error {
		if sent || scenario == "unused" {
			return nil
		}
		if scenario == "late" {
			run.Boundary("late")()
		}
		if !inReplay || scenario != "changed order" {
			save()
		}
		commits++
		if scenario == "missing receipt" {
			// Marking the row sent before the receipt prevents recovery.
			sent = true
			publish()
			receipts++
			return nil
		}
		if inReplay {
			switch scenario {
			case "skipped":
				t.Skip("broker unavailable")
			case "background":
				done := make(chan struct{})
				go func() {
					defer close(done)
					publish()
				}()
				<-done
				return nil
			case "unreachable":
				return nil
			case "recovered":
				defer func() { _ = recover() }()
			}
		}
		publish()
		sent = true
		return nil
	}
}

// Recover outside the delivery so the original panic value is observable.
func TestBoundaryDoesNotHideCleanupFailure(t *testing.T) {
	failure := errors.New("closing the publisher failed")
	calls := 0
	run, deliver := prepare(t, func(_ *testing.T, run *Run) func(context.Context) error {
		commit := run.Boundary("commit")
		return func(context.Context) error {
			calls++
			defer func() {
				if recover() == crash.Err {
					panic(failure)
				}
			}()
			commit()
			return nil
		}
	})
	run.worker.Start(nil)

	defer func() {
		if got := recover(); got != failure || calls != 1 {
			t.Errorf("got panic %v, deliveries %d, want original cleanup failure and no retry", got, calls)
		}
	}()
	_ = run.deliver(t.Context(), deliver, crash.Point{After: "boundary commit 1"})
}

func TestHTTPReplayDoesNotHideCleanupFailure(t *testing.T) {
	setup := guarded("order-42")
	normal, charge := prepare(t, setup)
	normal.worker.Start(nil)
	if err := normal.deliver(t.Context(), charge, crash.Point{}); err != nil {
		t.Fatal(err)
	}

	replay, charge := prepare(t, setup)
	at := crash.Point{Turns: normal.worker.Turns()}
	replay.worker.Start(at.Turns)
	failure := errors.New("closing the transaction failed")
	calls := 0
	handler := func(ctx context.Context) error {
		calls++
		// A defer can replace the in-flight crash without calling recover.
		defer func() { panic(failure) }()
		return charge(ctx)
	}

	defer func() {
		got := recover()
		if state := replay.worker.State(); !state.Crashed || state.After != "POST "+charges {
			t.Errorf("expected a crash after the charge response, got %+v", state)
		}
		if got != failure || calls != 1 {
			t.Errorf("got panic %v, deliveries %d, want the original cleanup failure and no retry", got, calls)
		}
	}()
	_ = replay.deliver(t.Context(), handler, at)
}

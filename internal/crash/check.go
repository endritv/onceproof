package crash

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/endritv/onceproof/internal/effects"
	"github.com/endritv/onceproof/internal/evidence"
)

// Point is where a run crashes: after the work named After, or after the next
// response in Turns. A normal run has neither.
type Point struct {
	After string
	Turns *Turns
}

type Run struct {
	Worker *Worker
	HTTP   *effects.RequestLog
	State  map[string]string
	// Did is how often each effect happened, and Allowed holds the effects
	// that a crash may repeat.
	Did     map[string]int
	Allowed map[string]bool
	// Work names the work that finished, to crash after, and Unseen the work
	// in which nothing was counted.
	Work, Unseen []string
}

type Report func(t *testing.T, crash string, repeats []effects.Repeat)

// Check compares a normal run with runs that crash after each piece of work
// and after each response. start does one run, and label is the format of a
// piece of work in a report.
//
// Each run is a subtest, because a Laravel test client keeps its database
// transaction open until its test ends, which blocks the next one's inserts.
func Check(t *testing.T, label string, start func(t *testing.T, at Point) (Run, error), report Report) {
	t.Helper()
	CheckRuns(t, label, false, start, report)
}

// CheckRuns also verifies missing work and replay coverage in strict mode.
func CheckRuns(t *testing.T, label string, strict bool, start func(t *testing.T, at Point) (Run, error), report Report) {
	t.Helper()
	var normal Run

	run := func(name string, at Point, judge func(t *testing.T, run Run)) bool {
		t.Helper()

		executed := false
		passed := t.Run(name, func(t *testing.T) {
			t.Helper()
			switch {
			case at.After != "":
				evidence.Phase(t, "after_work")
			case at.Turns != nil:
				evidence.Phase(t, "after_response")
			default:
				evidence.Phase(t, "baseline")
			}
			run, err := start(t, at)
			if err != nil {
				t.Fatalf("onceproof: %v", err)
			}
			executed = true
			if at != (Point{}) {
				effects.CheckState(t, normal.State, run.State)
				if strict {
					effects.CheckMissing(t, normal.Did, run.Did)
				}
			}
			judge(t, run)
		})
		if strict && passed && !executed {
			t.Errorf("onceproof: %q was skipped or filtered out. Run %s without subtest filters.", name, t.Name())
			return false
		}
		return passed
	}

	if !run("normal run", Point{}, func(t *testing.T, run Run) {
		t.Helper()
		normal = run
		if len(run.State) == 0 && !slices.ContainsFunc(slices.Collect(maps.Values(run.Did)), func(count int) bool { return count > 0 }) {
			run.Unseen = run.Work
		}
		for _, work := range run.Unseen {
			t.Logf("onceproof: saw no work that a crash could repeat in "+label+". Use Count for calls or inserts, and Check or Snapshot for updates to existing state.", work)
		}
	}) {
		return
	}
	// T.Run also returns true when a filter or t.Skip prevented the run.
	if normal.Worker == nil {
		t.Skipf("onceproof: the normal run was skipped or filtered out. Run %s without subtest filters.", t.Name())
	}
	turns := normal.Worker.Turns()
	turns.strict = strict
	responses := turns.Len()
	// A filter can drop the last replay without leaving a skip in the test log.
	evidence.Replays(t, len(normal.Work)+responses)
	reported := map[string]bool{}
	for _, work := range normal.Work {
		run("crash after "+work, Point{After: work}, func(t *testing.T, run Run) {
			t.Helper()
			repeats := run.HTTP.Repeats(normal.Did, run.Did, run.Allowed)
			for _, r := range repeats {
				reported[r.Effect] = true
			}
			if len(repeats) > 0 {
				report(t, fmt.Sprintf(label, work), repeats)
			}
		})
	}
	for i := range responses {
		name := fmt.Sprintf("crash after response %d", i+1)
		// A replay takes the next unused turn. If an earlier subtest never
		// took its turn, this one would crash after the wrong response.
		if len(turns.taken) != i {
			if strict {
				t.Errorf("onceproof: cannot verify %q because an earlier response was skipped", name)
				continue
			}
			t.Run(name, func(sub *testing.T) {
				evidence.Phase(sub, "after_response")
				sub.Skipf("onceproof: an earlier response was skipped. Run %s without subtest filters.", t.Name())
			})
			continue
		}
		run(name, Point{Turns: turns}, func(t *testing.T, run Run) {
			t.Helper()
			state := run.Worker.State()
			switch {
			case state.Missed != "":
				evidence.Issue(t, "unreachable_response")
				if strict {
					t.Fatalf("onceproof: can't crash after the response to %s from a separate goroutine", state.Missed)
				}
				t.Skipf("onceproof: can't crash after the response to %s, because the code under test sent the request from a goroutine that it started itself", state.Missed)
			case !state.Crashed:
				evidence.Issue(t, "unreachable_response")
				t.Fatal("onceproof: the code under test doesn't send the same requests in every run, so onceproof can't crash after each of them")
			}
			// An earlier crash can repeat the same work, which needs one report.
			repeats := slices.DeleteFunc(run.HTTP.Repeats(normal.Did, run.Did, run.Allowed), func(r effects.Repeat) bool {
				return reported[r.Effect]
			})
			for _, r := range repeats {
				reported[r.Effect] = true
			}
			if len(repeats) > 0 {
				report(t, "the response to "+state.After, repeats)
			}
		})
	}
}

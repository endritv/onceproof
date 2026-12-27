package crash

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/endritv/onceproof/internal/effects"
)

// Point is where a run crashes: after the work named After, or after the next
// response in Turns. A normal run has neither.
type Point struct {
	After string
	Turns *Turns
}

// Run is what happened in one run.
type Run struct {
	Worker *Worker
	// Did is how often each effect happened, and Allowed holds the effects
	// that a crash may repeat.
	Did     map[string]int
	Allowed map[string]bool
	// Work names the work that finished, to crash after, and Unseen the work
	// in which nothing was counted.
	Work, Unseen []string
}

// Report receives the work that a crash repeated.
type Report func(t *testing.T, crash string, repeats []effects.Repeat)

// Check compares a normal run with runs that crash after each piece of work
// and after each response. start does one run, and label is the format of a
// piece of work in a report.
//
// Each run is a subtest, because a Laravel test client keeps its database
// transaction open until its test ends, which blocks the next one's inserts.
func Check(t *testing.T, label string, start func(t *testing.T, at Point) (Run, error), report Report) {
	t.Helper()

	run := func(name string, at Point, judge func(t *testing.T, run Run)) bool {
		t.Helper()

		return t.Run(name, func(t *testing.T) {
			t.Helper()
			run, err := start(t, at)
			if err != nil {
				t.Fatalf("onceproof: %v", err)
			}
			judge(t, run)
		})
	}

	var normal Run
	if !run("normal run", Point{}, func(t *testing.T, run Run) {
		t.Helper()
		normal = run
		if !slices.ContainsFunc(slices.Collect(maps.Values(run.Did)), func(count int) bool { return count > 0 }) {
			run.Unseen = run.Work
		}
		for _, work := range run.Unseen {
			t.Logf("onceproof: saw no work that a crash could repeat in "+label+". If it does any, such as through an SDK, add it with Count.", work)
		}
	}) {
		return
	}
	// T.Run also returns true when a filter or t.Skip prevented the run.
	if normal.Worker == nil {
		t.Skipf("onceproof: the normal run was skipped or filtered out. Run %s without subtest filters.", t.Name())
	}
	reported := map[string]bool{}
	for _, work := range normal.Work {
		run("crash after "+work, Point{After: work}, func(t *testing.T, run Run) {
			t.Helper()
			repeats := effects.Compare(normal.Did, run.Did, run.Allowed)
			for _, r := range repeats {
				reported[r.Effect] = true
			}
			if len(repeats) > 0 {
				report(t, fmt.Sprintf(label, work), repeats)
			}
		})
	}
	turns := normal.Worker.Turns()
	for i := range turns.Len() {
		name := fmt.Sprintf("crash after response %d", i+1)
		// A replay takes the next unused turn. If an earlier subtest never
		// took its turn, this one would crash after the wrong response.
		if len(turns.taken) != i {
			t.Run(name, func(sub *testing.T) {
				sub.Skipf("onceproof: an earlier response was skipped. Run %s without subtest filters.", t.Name())
			})
			continue
		}
		run(name, Point{Turns: turns}, func(t *testing.T, run Run) {
			t.Helper()
			state := run.Worker.State()
			switch {
			case state.Missed != "":
				t.Skipf("onceproof: can't crash after the response to %s, because the code under test sent the request from a goroutine that it started itself", state.Missed)
			case !state.Crashed:
				t.Fatal("onceproof: the code under test doesn't send the same requests in every run, so onceproof can't crash after each of them")
			}
			// An earlier crash can repeat the same work, which needs one report.
			repeats := slices.DeleteFunc(effects.Compare(normal.Did, run.Did, run.Allowed), func(r effects.Repeat) bool {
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

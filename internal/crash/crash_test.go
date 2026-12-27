package crash

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// deliver recovers a crash, as the workers of both modules do. Its name is
// what recovers looks for.
func deliver(work func()) (crashed bool) {
	defer func() {
		if p := recover(); p != nil {
			err, ok := p.(error)
			crashed = ok && errors.Is(err, Err)
		}
	}()
	work()

	return false
}

func newWorker() *Worker { return NewWorker("github.com/endritv/onceproof/internal/crash.deliver") }

// TestTurns sends requests in another order in each run, as requests sent at
// the same time do. Each of them still gets its turn.
func TestTurns(t *testing.T) {
	normal := newWorker()
	normal.Start(nil)
	for _, request := range []string{"POST https://a.test/1", "POST https://a.test/1", "POST https://b.test/2", "POST https://c.test/red"} {
		normal.Responded(request)
	}
	turns := normal.Turns()
	if turns.Len() != 4 {
		t.Fatalf("got %d turns, want 4", turns.Len())
	}

	var after []string
	for _, order := range [][]string{
		{"POST https://b.test/2", "POST https://a.test/1", "POST https://a.test/1", "POST https://c.test/blue"},
		{"POST https://a.test/1", "POST https://a.test/1", "POST https://b.test/2", "POST https://c.test/green"},
		{"POST https://c.test/pink", "POST https://b.test/2", "POST https://a.test/1", "POST https://a.test/1"},
		{"POST https://b.test/2", "POST https://c.test/gray", "POST https://a.test/1", "POST https://a.test/1"},
		{"POST https://b.test/2", "POST https://c.test/gray", "POST https://a.test/1", "POST https://a.test/1"},
	} {
		worker := newWorker()
		worker.Start(turns)
		crashed := deliver(func() {
			for _, request := range order {
				worker.Responded(request)
			}
		})
		if crashed != worker.State().Crashed || crashed != worker.State().Dead {
			t.Errorf("crashed is %v, but the worker says %v and %v", crashed, worker.State().Crashed, worker.State().Dead)
		}
		after = append(after, worker.State().After)
	}
	want := []string{"POST https://b.test/2", "POST https://a.test/1", "POST https://c.test/...", "POST https://a.test/1", ""}
	if !slices.Equal(after, want) {
		t.Errorf("crashed after %q, want %q", after, want)
	}
}

func TestWorkerCrashesOnce(t *testing.T) {
	turns := &Turns{normal: map[string]int{"POST https://a.test/1": 2}, taken: map[string]bool{}}
	worker := newWorker()
	worker.Responded("POST https://a.test/1") // before Start, such as in setup
	worker.Start(turns)
	if !deliver(func() { worker.Responded("POST https://a.test/1") }) {
		t.Fatal("the worker didn't crash")
	}
	worker.Replace()
	if worker.State().Dead {
		t.Error("the new worker is dead")
	}
	if deliver(func() { worker.Responded("POST https://a.test/1") }) {
		t.Error("the worker crashed twice")
	}
}

func TestWorkerFindsWhoRecovers(t *testing.T) {
	var deep func(depth int, work func())
	deep = func(depth int, work func()) {
		if depth > 0 {
			deep(depth-1, work)
			return
		}
		work()
	}
	worker := newWorker()
	for _, depth := range []int{0, 63, 64, 65, 500} {
		var found bool
		deliver(func() { deep(depth, func() { found = CalledBy(worker.recoverer) }) })
		if !found {
			t.Errorf("missed the function that recovers %d calls up", depth)
		}
	}

	worker.Start(&Turns{normal: map[string]int{"POST https://a.test/1": 1}, taken: map[string]bool{}})
	done := make(chan struct{})
	deliver(func() {
		go func() {
			defer close(done)
			worker.Responded("POST https://a.test/1") // would end the test if it panicked
		}()
		<-done
	})
	if worker.State().Crashed || worker.State().Missed == "" {
		t.Errorf("crashed is %v and missed is %q for a goroutine of its own", worker.State().Crashed, worker.State().Missed)
	}
}

// A replay-only write or an extra attempt cannot stand in for a baseline reply.
func TestStrictTurnsOnlyCoverBaselineResponses(t *testing.T) {
	const charge, receipt = "POST https://pay.test/charges", "POST https://mail.test/receipt"
	normal := newWorker()
	normal.Start(nil)
	normal.Responded(charge)
	normal.Responded(receipt)
	turns := normal.Turns()
	turns.strict = true
	for _, test := range []struct {
		order []string
		want  string
	}{
		{[]string{"POST https://pay.test/debug", charge}, charge},
		{[]string{charge, charge, receipt}, receipt},
	} {
		worker := newWorker()
		worker.Start(turns)
		deliver(func() {
			for _, request := range test.order {
				worker.Responded(request)
			}
		})
		if after := worker.State().After; after != test.want {
			t.Errorf("crashed after %q, want %q", after, test.want)
		}
	}
}

func TestReplacementSurvivesTheRemainingResponses(t *testing.T) {
	baseline := newWorker()
	baseline.Start(nil)
	baseline.Responded(capture)
	worker := newWorker()
	worker.Start(baseline.Turns())

	worker.Kill()
	dead := worker.State()
	worker.Replace()
	crashedAgain := deliver(func() { worker.Responded(capture) })

	if !dead.Crashed || !dead.Dead || dead.After != "" {
		t.Errorf("a step crash was attributed to a reply: %+v", dead)
	}
	if got := worker.State(); crashedAgain || got.Dead || !got.Crashed || got.After != "" {
		t.Errorf("the replacement must retain the original crash without dying again: %+v", got)
	}
}

func TestRecoveredCrashNamesTheLostResponse(t *testing.T) {
	baseline := newWorker()
	baseline.Start(nil)
	baseline.Responded(capture)
	worker := newWorker()
	worker.Start(baseline.Turns())

	escaped := deliver(func() {
		defer func() { _ = recover() }()
		worker.Responded(capture)
	})

	state := worker.State()
	if escaped || !state.Dead || !strings.Contains(state.Recovered().Error(), "recovered from the simulated crash after the response to "+capture) {
		t.Fatalf("recovery must identify the response the dead worker consumed: %+v", state)
	}
}

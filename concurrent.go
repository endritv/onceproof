package onceproof

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/endritv/onceproof/internal/effects"
	"github.com/endritv/onceproof/internal/evidence"
)

// Concurrent checks whether two workers handling the same message at once
// repeat work. It compares one delivery with two deliveries released together
// from a start gate. It doesn't simulate a crash or force a particular order.
//
// As with [Func], setup creates fresh state for each run. In the second run
// both goroutines call the same function. Its shared state and any response
// handlers must be safe for concurrent use. Return errors to the test instead
// of calling t.Fatal from a worker. Both workers finish before counts and
// state checks run.
func Concurrent(t *testing.T, setup func(t *testing.T, run *Run) func(context.Context) error) {
	t.Helper()

	concurrent(t, setup, false)
}

// StrictConcurrent applies the provider and missing-effect checks of [StrictFunc]
// to [Concurrent]. Both the baseline and the pair must run.
func StrictConcurrent(t *testing.T, setup func(t *testing.T, run *Run) func(context.Context) error) {
	t.Helper()
	concurrent(t, setup, true)
}

func concurrent(t *testing.T, setup func(t *testing.T, run *Run) func(context.Context) error, strict bool) {
	t.Helper()
	var normal map[string]int
	var baseline map[string]string
	paired := false
	parent := t
	check := func(t *testing.T, pair bool) {
		t.Helper()
		run, handle := prepareMode(t, parent, setup, strict)
		if len(run.boundaries.hits) != 0 {
			t.Fatal("onceproof: Boundary requires Func or StrictFunc, concurrent deliveries do not simulate crashes")
		}
		did, err := effects.During(run.countEffects, func() error {
			if pair {
				return deliverTogether(t.Context(), handle)
			}
			return handle(t.Context())
		})
		if err != nil {
			t.Fatalf("onceproof: %v", err)
		}
		run.httpLog.Log(t)
		if err := run.checkState(); err != nil {
			evidence.Issue(t, "check_failed")
			t.Errorf("onceproof: %v", err)
		}
		state, err := run.snapshots.Read()
		if err != nil {
			t.Fatalf("onceproof: %v", err)
		}
		if !pair {
			baseline = state
			normal = did
			return
		}
		paired = true
		effects.CheckState(t, baseline, state)
		if strict {
			effects.CheckMissing(t, normal, did)
		}
		repeats := run.httpLog.Repeats(normal, did, run.allowed)
		if len(repeats) > 0 {
			evidence.Issue(t, "extra_effect")
		}
		for _, r := range repeats {
			t.Errorf("onceproof: concurrent deliveries repeat work\n  %s", r)
		}
	}
	if !t.Run("normal run", func(t *testing.T) {
		t.Helper()
		evidence.Phase(t, "baseline")
		check(t, false)
	}) {
		return
	}
	if normal == nil {
		if strict {
			t.Fatal("onceproof: the normal run was skipped or filtered out")
		}
		t.Skipf("onceproof: the normal run was skipped or filtered out. Run %s without subtest filters.", t.Name())
	}
	evidence.Replays(t, 1)
	passed := t.Run("concurrent deliveries", func(t *testing.T) {
		t.Helper()
		evidence.Phase(t, "concurrent")
		check(t, true)
	})
	if strict && passed && !paired {
		t.Error("onceproof: concurrent deliveries were skipped or filtered out")
	}
}

func deliverTogether(ctx context.Context, handle func(context.Context) error) error {
	var ready, workers sync.WaitGroup
	var errs [2]error
	start := make(chan struct{})
	pair := newPair()
	ready.Add(len(errs))
	for i := range errs {
		workers.Go(func() {
			defer close(pair[i].done)
			ready.Done()
			<-start
			errs[i] = handle(context.WithValue(ctx, rendezvousKey{}, pair[i]))
		})
	}
	ready.Wait()
	close(start)
	workers.Wait()

	return errors.Join(errs[:]...)
}

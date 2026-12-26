package onceproof

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/endritv/onceproof/internal/effects"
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

	var normal map[string]int
	check := func(t *testing.T, pair bool) {
		t.Helper()
		run, handle := prepare(t, setup)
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
			t.Errorf("onceproof: %v", err)
		}
		if !pair {
			normal = did
			return
		}
		for _, r := range effects.Compare(normal, did, run.allowed) {
			t.Errorf("onceproof: concurrent deliveries repeat work\n  %s   expected %d, got %d", r.Effect, r.Want, r.Got)
		}
	}
	if !t.Run("normal run", func(t *testing.T) {
		t.Helper()
		check(t, false)
	}) {
		return
	}
	if normal == nil {
		t.Skipf("onceproof: the normal run was skipped or filtered out. Run %s without subtest filters.", t.Name())
	}
	t.Run("concurrent deliveries", func(t *testing.T) {
		t.Helper()
		check(t, true)
	})
}

func deliverTogether(ctx context.Context, handle func(context.Context) error) error {
	var ready, workers sync.WaitGroup
	var errs [2]error
	start := make(chan struct{})
	ready.Add(len(errs))
	for i := range errs {
		workers.Go(func() {
			ready.Done()
			<-start
			errs[i] = handle(ctx)
		})
	}
	ready.Wait()
	close(start)
	workers.Wait()

	return errors.Join(errs[:]...)
}

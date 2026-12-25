package laravelgo

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/endritv/onceproof/internal/effects"
	"go.laravel.com/laraveltest"
	"go.laravel.com/workflow"
)

// maxAdvances stops a workflow that never ends. Each sleep and retry takes one
// advance.
const maxAdvances = 1000

// checkWorkflow compares a normal run of the workflow with a run that crashes
// after each of its steps, and reports the work that each crash repeated.
func checkWorkflow(t *testing.T, newClient func(testing.TB, ...laraveltest.Option) *laraveltest.Client, setup func(app *App) any, report func(t *testing.T, crash string, repeats []effects.Repeat)) {
	t.Helper()

	// Each run is a subtest, because a client keeps its database transaction
	// open until its test ends, which blocks the next client's inserts.
	run := func(t *testing.T, crashAfter string) (app *App, steps []string, did map[string]int) {
		t.Helper()

		app, err := boot(t, newClient)
		if err != nil {
			t.Fatalf("onceproof: %v", err)
		}
		wf := setup(app)
		did, err = effects.During(app.countEffects, func() error {
			steps, err = drive(app, wf, crashAfter)
			return err
		})
		if err != nil {
			t.Fatalf("onceproof: %v", err)
		}

		return app, steps, did
	}

	var steps []string
	var normal map[string]int
	if !t.Run("normal run", func(t *testing.T) {
		t.Helper()
		_, steps, normal = run(t, "")
	}) {
		return
	}
	for _, step := range steps {
		t.Run("crash after "+step, func(t *testing.T) {
			t.Helper()
			app, _, crashed := run(t, step)
			if repeats := effects.Compare(normal, crashed, app.allowed); len(repeats) > 0 {
				report(t, fmt.Sprintf("the step %q", step), repeats)
			}
		})
	}
}

// drive runs the workflow to its end and returns the names of the steps that
// completed. It crashes once after the step named crashAfter, unless that's
// empty.
func drive(app *App, wf any, crashAfter string) ([]string, error) {
	ctx := app.Context()
	workflows := workflow.From(ctx)
	id, err := workflows.Save(ctx, wf)
	if err != nil {
		return nil, err
	}

	// A second engine on the application's own store can crash without a
	// change to the application's options.
	store := &crashStore{Store: workflows.Store(), step: crashAfter}
	engine, err := workflow.New(workflow.Config{Workflows: []any{wf}, Store: store, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		return nil, err
	}

	for range maxAdvances {
		if err := engine.Advance(ctx, id, nil); err != nil && !errors.Is(err, errCrashed) {
			return nil, err
		}
		info, _, err := workflow.Find(ctx, id)
		if err != nil {
			return nil, err
		}
		if info.Status.Ended() {
			return finished(info, crashAfter, store.crashed)
		}
		if tokens := info.WaitingFor(); len(tokens) > 0 {
			return nil, fmt.Errorf("the workflow waits for %q, and workflows that wait for a value aren't supported yet", strings.Join(tokens, ", "))
		}
		if info.WakeAt.After(app.Now()) {
			app.TravelTo(info.WakeAt)
		}
	}

	return nil, fmt.Errorf("the workflow was still running after %d advances", maxAdvances)
}

// finished returns the steps that a run completed, or why the run can't be
// compared with another.
func finished(info workflow.RunInfo, crashAfter string, crashed bool) ([]string, error) {
	switch {
	case info.Status != workflow.Completed && crashed:
		return nil, fmt.Errorf("the workflow completes normally, but %s after the crash that followed the step %q: %s", info.Status, crashAfter, info.Error)
	case info.Status != workflow.Completed:
		return nil, fmt.Errorf("the workflow %s without a crash, so there is nothing to compare: %s", info.Status, info.Error)
	case crashAfter != "" && !crashed:
		return nil, fmt.Errorf("the workflow never reached the step %q this time, so it doesn't take the same steps in every run", crashAfter)
	}

	var steps []string
	for _, step := range info.Steps {
		if step.Kind == workflow.KindStep && step.Status == workflow.Completed {
			steps = append(steps, step.Name)
		}
	}
	if len(steps) == 0 {
		return nil, errors.New("the workflow has no steps, so a crash can't repeat any")
	}

	return steps, nil
}

// errCrashed is what a crashed worker's writes fail with.
var errCrashed = errors.New("onceproof: simulated crash")

// crashStore is a workflow store whose worker crashes the first time it saves
// the result of the step named step.
type crashStore struct {
	workflow.Store
	step string

	// mu guards the fields below, because steps can run at the same time.
	mu      sync.Mutex
	crashed bool
	// dead is set from the crash until the next worker claims the run.
	dead bool
}

// Claim lets a new worker take over the run.
func (s *crashStore) Claim(ctx context.Context, id workflow.RunID, lease time.Duration) (workflow.Claim, error) {
	s.mu.Lock()
	s.dead = false
	s.mu.Unlock()

	return s.Store.Claim(ctx, id, lease)
}

// Record saves nothing for a dead worker, including the steps that ran beside
// the one it crashed after.
func (s *crashStore) Record(ctx context.Context, id workflow.RunID, lease workflow.Lease, entry workflow.Entry) error {
	s.mu.Lock()
	if !s.crashed && entry.Kind == workflow.KindStep && entry.Name == s.step && entry.Status == workflow.Completed {
		s.crashed, s.dead = true, true
	}
	dead := s.dead
	s.mu.Unlock()
	if dead {
		return errCrashed
	}

	return s.Store.Record(ctx, id, lease, entry)
}

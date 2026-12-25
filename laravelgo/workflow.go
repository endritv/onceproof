package laravelgo

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/endritv/onceproof/internal/crash"
	"github.com/endritv/onceproof/internal/effects"
	"go.laravel.com/laraveltest"
	"go.laravel.com/workflow"
)

// maxAdvances stops a workflow that never ends. Each sleep and retry takes one
// advance.
const maxAdvances = 1000

// checkWorkflow reports the work that a crash repeats, after each step of the
// workflow and after each response.
func checkWorkflow(t *testing.T, newClient func(testing.TB, ...laraveltest.Option) *laraveltest.Client, setup func(app *App) any, report crash.Report) {
	t.Helper()

	crash.Check(t, "the step %q", func(t *testing.T, at crash.Point) (crash.Run, error) {
		t.Helper()
		app, err := boot(t, newClient)
		if err != nil {
			return crash.Run{}, err
		}
		wf := setup(app)
		var steps []string
		did, err := effects.During(app.countEffects, func() error {
			steps, err = drive(app, wf, at)
			return err
		})

		return crash.Run{Worker: app.worker, Did: did, Allowed: app.allowed, Work: steps, Unseen: app.unseen}, err
	}, report)
}

// drive runs the workflow to its end and returns the names of the steps that
// completed. It crashes once, at the given point.
func drive(app *App, wf any, at crash.Point) ([]string, error) {
	ctx := app.Context()
	workflows := workflow.From(ctx)
	id, err := workflows.Save(ctx, wf)
	if err != nil {
		return nil, err
	}

	// A second engine on the application's own store can crash without a
	// change to the application's options.
	store := &crashStore{Store: workflows.Store(), step: at.After, worker: app.worker}
	engine, err := workflow.New(workflow.Config{Workflows: []any{wf}, Store: store, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		return nil, err
	}

	if at == (crash.Point{}) {
		store.saved = app.notice
		if err := app.notice(""); err != nil {
			return nil, err
		}
	}
	app.worker.Start(at.Turns)
	for range maxAdvances {
		if err := engine.Advance(ctx, id, nil); err != nil && !errors.Is(err, crash.Err) {
			return nil, err
		}
		if state := app.worker.State(); state.Dead && !store.stopped.Load() {
			return nil, state.Recovered()
		}
		info, _, err := workflow.Find(ctx, id)
		if err != nil {
			return nil, err
		}
		if info.Status.Ended() {
			return finished(info, at.After, app.worker.State())
		}
		if tokens := info.WaitingFor(); len(tokens) > 0 {
			// An answer that arrives keeps the wait from timing out.
			if err := app.answer(ctx, store.Store, tokens); err != nil {
				return nil, err
			}
			continue
		}
		if info.WakeAt.After(app.Now()) {
			app.TravelTo(info.WakeAt)
		}
	}

	return nil, fmt.Errorf("the workflow was still running after %d advances", maxAdvances)
}

// answer gives the workflow the next value for each of tokens that has one. It
// goes to the store, because [workflow.Resume] would also let the application's
// own engine continue the run, which never crashes.
func (a *App) answer(ctx context.Context, store workflow.Store, tokens []string) error {
	answered := false
	for _, token := range tokens {
		if len(a.answers[token]) == 0 {
			continue
		}
		value, err := json.Marshal(a.answers[token][0])
		if err != nil {
			return fmt.Errorf("the answer for %q can't be encoded: %w", token, err)
		}
		if _, _, err := store.Resume(ctx, token, string(value)); err != nil {
			return err
		}
		a.answers[token], answered = a.answers[token][1:], true
	}
	if !answered {
		return fmt.Errorf("the workflow waits for %q, which has no answer left: add one in setup with app.Resume", strings.Join(tokens, ", "))
	}

	return nil
}

// finished returns the steps that a run completed, or why the run can't be
// compared with another.
func finished(info workflow.RunInfo, step string, worker crash.State) ([]string, error) {
	switch {
	case info.Status != workflow.Completed && worker.Crashed:
		return nil, fmt.Errorf("the workflow completes normally, but %s after the crash: %s", info.Status, info.Error)
	case info.Status != workflow.Completed:
		return nil, fmt.Errorf("the workflow %s without a crash, so there is nothing to compare: %s", info.Status, info.Error)
	case step != "" && !worker.Crashed:
		return nil, fmt.Errorf("the workflow never reached the step %q this time, so it doesn't take the same steps in every run", step)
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

// crashStore is a workflow store whose worker crashes when it saves the result
// of the step named step, and that saves nothing for a dead worker.
type crashStore struct {
	workflow.Store
	step   string
	worker *crash.Worker
	// stopped is set when the engine sees that the crash ended the work.
	stopped atomic.Bool
	// saved, if set, gets the name of each step that completed.
	saved func(step string) error
}

// Claim lets a new worker take over the run.
func (s *crashStore) Claim(ctx context.Context, id workflow.RunID, lease time.Duration) (workflow.Claim, error) {
	s.worker.Replace()

	return s.Store.Claim(ctx, id, lease)
}

// Record saves nothing for a dead worker, including the steps that ran beside
// the one it crashed in.
func (s *crashStore) Record(ctx context.Context, id workflow.RunID, lease workflow.Lease, entry workflow.Entry) error {
	if !s.worker.State().Crashed && entry.Kind == workflow.KindStep && entry.Name == s.step && entry.Status == workflow.Completed {
		s.worker.Kill()
		s.stopped.Store(true)
	}
	if s.worker.State().Dead {
		if strings.Contains(entry.Error, crash.Err.Error()) {
			s.stopped.Store(true)
		}
		return crash.Err
	}
	// Steps that run at once can't be told apart. Their work counts for the
	// next step on the goroutine of Handle.
	if s.saved != nil && entry.Kind == workflow.KindStep && entry.Status == workflow.Completed && crash.CalledBy("go.laravel.com/workflow.drive") {
		if err := s.saved(entry.Name); err != nil {
			return err
		}
	}

	return s.Store.Record(ctx, id, lease, entry)
}

// Release only gives up a dead worker's lease, which would otherwise expire by
// the real clock. A dead worker can't save how the run ended.
func (s *crashStore) Release(ctx context.Context, id workflow.RunID, lease workflow.Lease, outcome workflow.Outcome, now time.Time) error {
	if !s.worker.State().Dead {
		return s.Store.Release(ctx, id, lease, outcome, now)
	}
	if strings.Contains(outcome.Error, crash.Err.Error()) {
		s.stopped.Store(true)
	}

	return errors.Join(crash.Err, s.Store.Release(ctx, id, lease, workflow.Outcome{Status: workflow.Waiting, WakeAt: now}, now))
}

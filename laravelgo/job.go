package laravelgo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/endritv/onceproof/internal/crash"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
)

// queuedJobs is how [Job] runs its work.
var queuedJobs = kind{
	label:     "%s",
	key:       "string(queue.AttemptOf(ctx).ID())",
	recoverer: "go.laravel.com/queue.",
	run:       process,
}

// Job fails the test when a crash makes a queued job repeat work.
//
// It works like [Workflow], but crashes after the job's work and before the
// worker deletes the job from the queue, and after each response. A worker of
// the application then runs the job again, as it does after a real crash. Jobs
// that the job dispatches run as part of it.
//
// Laravel runs a job again only if its [queue.Options] allow more than one try.
// There is nothing to test for other jobs, and the test says so in its log.
//
// setup prepares each run and returns the job:
//
//	func TestSendInvoiceSurvivesACrash(t *testing.T) {
//		laravelgo.Job(t, tests.New, func(app *laravelgo.App) any {
//			return jobs.SendInvoice{InvoiceID: app.Create(factories.Invoice).ID}
//		})
//	}
func Job(t *testing.T, newClient func(testing.TB, ...laraveltest.Option) *laraveltest.Client, setup func(app *App) any) {
	t.Helper()

	check(t, queuedJobs, newClient, setup, queuedJobs.report)
}

// StrictJob applies the checks of [StrictWorkflow] to a queued job.
// A job that cannot retry fails the check.
func StrictJob(t *testing.T, newClient func(testing.TB, ...laraveltest.Option) *laraveltest.Client, setup func(app *App) any) {
	t.Helper()
	k := queuedJobs
	k.strict = true
	check(t, k, newClient, setup, k.report)
}

// runsAgain reports whether Laravel runs the job again after a crash, which
// uses up one try and counts as one error.
func runsAgain(job any) bool {
	with, ok := job.(interface{ JobOptions() queue.Options })
	if !ok {
		return false
	}
	options := with.JobOptions()

	return (options.Tries > 1 || options.RetryFor > 0) && options.MaxErrors != 1
}

// process runs the job until it leaves the queue. It crashes once, at the given
// point. It returns no work for a job that a crash can't repeat.
func process(app *App, job any, at crash.Point) ([]string, error) {
	if !runsAgain(job) {
		return nil, nil
	}
	ctx := app.Context()
	queued := &delivery{crashes: at.After != "", worker: app.worker}
	worker, err := queued.prepare(ctx, queue.From(ctx).DefaultConnection(), job)
	if err != nil {
		return nil, err
	}

	app.worker.Start(at.Turns)
	return queued.run(ctx, app, worker.Process)
}

// Resolve the worker before dispatch so a bad connection can't strand a
// unique job's lock.
func (d *delivery) prepare(ctx context.Context, connection string, job any) (*queue.Worker, error) {
	worker, err := queue.From(ctx).Worker(connection)
	if err != nil {
		return nil, err
	}
	if err := d.dispatch(ctx, job); err != nil {
		return nil, err
	}
	return worker, nil
}

// run retries job failures under Laravel's policy. A failure to settle the
// reservation is a queue error, so the outcome of the attempt is unknown.
func (d *delivery) run(ctx context.Context, app *App, attempt func(context.Context, queue.Reserved) (queue.Processed, error)) ([]string, error) {
	for d.tries < maxAdvances {
		d.tries++
		processed, err := attempt(ctx, d)
		if err != nil {
			return nil, err
		}
		state := d.worker.State()
		switch {
		case state.Dead && state.After != "" && (processed.Err == nil || !strings.Contains(processed.Err.Error(), crash.Err.Error())):
			return nil, state.Recovered()
		case state.Dead:
			d.worker.Replace()
		case processed.Outcome == queue.Succeeded, processed.Outcome == queue.Deleted:
			return []string{"the job"}, nil
		case processed.Outcome == queue.Released, processed.Outcome == queue.Retrying:
			app.Travel(d.delay)
		case state.Crashed:
			return nil, fmt.Errorf("the job succeeds normally, but %s after the crash: %w", processed.Outcome, processed.Err)
		default:
			return nil, fmt.Errorf("the job %s without a crash, so there is nothing to compare: %w", processed.Outcome, processed.Err)
		}
	}

	return nil, fmt.Errorf("the job was still on the queue after %d tries", maxAdvances)
}

// delivery is a queue that holds one job, and the job on it. Its worker can
// crash before it deletes the job.
type delivery struct {
	name    string
	payload []byte
	tries   int
	delay   time.Duration
	crashes bool
	worker  *crash.Worker
}

// dispatch encodes the job once, because every try gets the same ID. It uses a
// queue of its own, since the application's runs jobs at once in tests.
func (d *delivery) dispatch(ctx context.Context, job any) error {
	config := queue.Config{
		Default:     "onceproof",
		Connections: map[string]queue.Connection{"onceproof": {Driver: d}},
		Testing:     true,
		Jobs:        []any{job},
		Cache:       cache.From(ctx),
		Logger:      slog.New(slog.DiscardHandler),
	}
	if hasDatabase(ctx) {
		config.Databases = map[string]*db.DB{"": db.From(ctx)}
	}
	q, err := queue.New(config)
	if err != nil {
		return err
	}
	if _, err := q.Dispatch(ctx, job); err != nil {
		return err
	}
	if d.payload == nil {
		return errors.New("the job never reached the queue, because a job like it holds its unique lock")
	}

	return nil
}

func (d *delivery) Push(_ context.Context, name string, payload []byte, _ time.Duration) error {
	d.name, d.payload = name, bytes.Clone(payload)
	return nil
}

func (d *delivery) Reserve(context.Context, []string) (queue.Reserved, error) { return d, nil }
func (d *delivery) Clear(context.Context, string) (int64, error)              { return 0, nil }
func (d *delivery) Queue() string                                             { return d.name }
func (d *delivery) Payload() []byte                                           { return bytes.Clone(d.payload) }
func (d *delivery) Attempts() int                                             { return d.tries }
func (d *delivery) Renew(context.Context) (bool, error)                       { return true, nil }

// Delete reports that a dead worker doesn't own the job, so that Laravel
// doesn't finish anything for it.
func (d *delivery) Delete(context.Context) (bool, error) {
	if d.crashes && !d.worker.State().Crashed {
		d.worker.Kill()
	}

	return !d.worker.State().Dead, nil
}

func (d *delivery) Release(_ context.Context, delay time.Duration) (bool, error) {
	d.delay = delay
	return !d.worker.State().Dead, nil
}

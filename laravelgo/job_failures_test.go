package laravelgo

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/endritv/onceproof/internal/crash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
)

type singleAttemptCharge struct{}

func (singleAttemptCharge) Handle(ctx context.Context) error { return charge(ctx) }

func queueOnlyClient(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	opts := options()
	opts.Jobs = append(opts.Jobs, singleAttemptCharge{})
	return laraveltest.New(t, opts, append(with, laraveltest.Env(map[string]string{"DATABASE_URL": ""}))...)
}

func TestProcessSkipsJobsWithDefaultOptions(t *testing.T) {
	app, err := boot(t, queueOnlyClient, queuedJobs.recoverer)
	if err != nil {
		t.Fatal(err)
	}

	work, err := process(app, singleAttemptCharge{}, crash.Point{After: "the job"})

	if err != nil || work != nil || app.worker.State().Crashed {
		t.Fatalf("a job without JobOptions cannot be replayed, got %v, %v, %v", work, err, app.worker.State())
	}
	app.HTTP.AssertNothingSent()
}

func TestProcessRejectsInvoiceBeforeDispatch(t *testing.T) {
	for _, test := range []struct {
		name            string
		withoutDatabase bool
		job             billInvoice
		want            string
	}{
		{name: "missing database", withoutDatabase: true, job: billInvoice{Invoice: invoice{ID: 7}}, want: "Config.Databases has none"},
		{name: "unsaved invoice", job: billInvoice{}, want: "with no ID"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := newClient
			if test.withoutDatabase {
				client = queueOnlyClient
			}
			app, err := boot(t, client, queuedJobs.recoverer)
			if err != nil {
				t.Fatal(err)
			}

			work, err := process(app, test.job, crash.Point{After: "the job"})

			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "billInvoice") {
				t.Fatalf("got %v, want billInvoice error containing %q", err, test.want)
			}
			if work != nil || app.worker.State().Crashed {
				t.Errorf("invalid dispatch should stop before processing, got %v, %v", work, app.worker.State())
			}
			app.HTTP.AssertNothingSent()
		})
	}
}

func TestMissingWorkerLeavesUniqueJobAvailable(t *testing.T) {
	app, err := boot(t, queueOnlyClient, queuedJobs.recoverer)
	if err != nil {
		t.Fatal(err)
	}
	ctx := app.Context()
	job := task{Name: "unique"}
	first := &delivery{worker: app.worker}

	worker, err := first.prepare(ctx, "unconfigured", job)

	if worker != nil || err == nil || !strings.Contains(err.Error(), `no queue connection named "unconfigured"`) {
		t.Fatalf("got worker %v, error %v, want missing queue connection", worker, err)
	}
	if first.Payload() != nil {
		t.Fatal("job was queued without a worker")
	}
	// A second dispatch would be suppressed if the first had taken the lock.
	work, err := process(app, job, crash.Point{})
	if err != nil || len(work) != 1 || work[0] != "the job" {
		t.Fatalf("retry on the default connection returned %v, %v, want one completed job", work, err)
	}
	app.HTTP.AssertSentCount(1)
}

// Only the acknowledgement fails. Laravel still runs the payment handler
// and settles the reservation through its real worker.
type failedAck struct {
	queue.Reserved
	err   error
	calls int
}

func (j *failedAck) Delete(context.Context) (bool, error) {
	j.calls++
	return false, j.err
}

func TestSettlementErrorStopsReplay(t *testing.T) {
	app, err := boot(t, queueOnlyClient, queuedJobs.recoverer)
	if err != nil {
		t.Fatal(err)
	}
	ctx := app.Context()
	job := &delivery{worker: app.worker}
	worker, err := job.prepare(ctx, queue.From(ctx).DefaultConnection(), task{Name: "stable key"})
	if err != nil {
		t.Fatal(err)
	}
	lost := errors.New("queue unavailable while acknowledging the job")
	ack := &failedAck{err: lost}
	app.worker.Start(nil)

	work, err := job.run(ctx, app, func(ctx context.Context, reserved queue.Reserved) (queue.Processed, error) {
		ack.Reserved = reserved
		return worker.Process(ctx, ack)
	})

	if !errors.Is(err, lost) || work != nil {
		t.Fatalf("got work %v, error %v, want the queue error without a success result", work, err)
	}
	if ack.Reserved != job || ack.calls != 1 || job.Attempts() != 1 || app.worker.State().Crashed {
		t.Errorf("got %d acknowledgements and %d attempts, worker %v", ack.calls, job.Attempts(), app.worker.State())
	}
	sent := app.HTTP.Sent()
	if len(sent) != 1 || sent[0].URL != api+"/charges" || sent[0].Header.Get("Idempotency-Key") == "" {
		t.Fatal("expected one keyed payment before the failed acknowledgement")
	}
}

func TestDeliveryKeepsReservedPayloadUntilAcknowledged(t *testing.T) {
	ctx := t.Context()
	job := &delivery{worker: crash.NewWorker(queuedJobs.recoverer)}
	driver, err := queue.New(queue.Config{
		Default:     "jobs",
		Connections: map[string]queue.Connection{"jobs": {Driver: job, Queue: "payments"}},
		Jobs:        []any{task{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := driver.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := driver.Dispatch(ctx, task{Name: "stable key"}); err != nil {
		t.Fatal(err)
	}
	worker, err := driver.Worker("jobs")
	if err != nil {
		t.Fatal(err)
	}
	original := bytes.Clone(job.Payload())

	reserved, err := worker.Reserve(ctx, []string{"payments"})
	if err != nil || reserved == nil {
		t.Fatalf("failed to reserve the job: %v", err)
	}
	held, err := reserved.Renew(ctx)
	if err != nil || !held {
		t.Fatalf("reservation renewal returned %v, %v", held, err)
	}
	cleared, err := driver.Clear(ctx, "jobs", "payments")

	if err != nil || cleared != 0 {
		t.Fatalf("clearing pending jobs returned %d, %v, want no deletions", cleared, err)
	}
	if reserved.Queue() != "payments" || len(original) == 0 || !bytes.Equal(reserved.Payload(), original) {
		t.Fatal("renewing and clearing must preserve the reserved payment")
	}
	// A consumer that mutates its copy cannot damage a later retry.
	reserved.Payload()[0] ^= 0xff
	if !bytes.Equal(reserved.Payload(), original) {
		t.Fatal("the worker mutated the stored job")
	}
	if held, err := reserved.Delete(ctx); err != nil || !held {
		t.Fatalf("acknowledgement returned %v, %v", held, err)
	}
}

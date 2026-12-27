package laravelgo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/endritv/onceproof/internal/crash"
	"github.com/endritv/onceproof/internal/effects"
	"go.laravel.com/db"
	"go.laravel.com/httpclient"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
)

type task struct {
	Name string `json:"name"`
}

func (j task) Handle(ctx context.Context) error { return tasks[j.Name](ctx) }

func (j task) JobOptions() queue.Options {
	if options, ok := taskOptions[j.Name]; ok {
		return options
	}

	return queue.Options{Tries: 3}
}

var taskOptions = map[string]queue.Options{
	"one try":          {},
	"retries for":      {RetryFor: time.Hour},
	"one error":        {Tries: 3, MaxErrors: 1},
	"unique":           {Tries: 3, Unique: true},
	"debounced":        {Tries: 3, DebounceFor: time.Minute},
	"releases forever": {RetryFor: time.Hour},
	"runs out of time": {RetryFor: time.Hour},
	"needs both tries": {Tries: 2},
}

func charge(ctx context.Context) error { return send(ctx, "POST", "/charges", "") }

func attemptKey(ctx context.Context) string { return string(queue.AttemptOf(ctx).ID()) }

func chargeOnSecondTry(ctx context.Context, first error) error {
	if queue.AttemptOf(ctx).Number() == 1 {
		return first
	}

	return charge(ctx)
}

var tasks = map[string]func(ctx context.Context) error{
	"lost reply": func(ctx context.Context) error {
		_, err := httpclient.Retry(2).Header("Idempotency-Key", attemptKey(ctx)).Post(ctx, api+"/charges")
		return err
	},
	"no key":      charge,
	"one try":     charge,
	"retries for": charge,
	"one error":   charge,
	"unique":      charge,
	"debounced":   charge,
	"stable key":  func(ctx context.Context) error { return send(ctx, "POST", "/charges", attemptKey(ctx)) },
	"email":       func(ctx context.Context) error { return customer.Send(ctx, receipt{}) },
	"row":         func(ctx context.Context) error { return pay(ctx, "paid") },
	"guarded":     func(ctx context.Context) error { return chargeOnce(ctx, "order", "/charges", "") },
	"guarded, with a key": func(ctx context.Context) error {
		return chargeOnce(ctx, "order", "/charges", attemptKey(ctx))
	},
	"guarded in a transaction": func(ctx context.Context) error { return chargeInTransaction(ctx, "") },
	"guarded in a transaction, with a key": func(ctx context.Context) error {
		return chargeInTransaction(ctx, attemptKey(ctx))
	},
	"deletes itself":   func(ctx context.Context) error { return errors.Join(charge(ctx), queue.Delete()) },
	"releases itself":  func(ctx context.Context) error { return chargeOnSecondTry(ctx, queue.Release(time.Hour)) },
	"fails once":       func(ctx context.Context) error { return chargeOnSecondTry(ctx, errors.New("busy")) },
	"needs both tries": func(ctx context.Context) error { return chargeOnSecondTry(ctx, errors.New("busy")) },
	"releases forever": func(context.Context) error { return queue.Release(0) },
	"runs out of time": func(context.Context) error { return queue.Release(20 * time.Minute) },
	"always fails":     func(context.Context) error { return errors.New("declined") },
	"no work":          func(context.Context) error { return nil },
	"dispatches a job": func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, task{Name: "no key"})
		return err
	},
	"own goroutine": func(ctx context.Context) error {
		done := make(chan error)
		go func() { done <- charge(ctx) }()
		return <-done
	},
	"recovers": func(ctx context.Context) error {
		defer func() { _ = recover() }()
		return send(ctx, "POST", "/charges", attemptKey(ctx))
	},
}

func jobReports(t *testing.T, name string) []string {
	t.Helper()

	var got []string
	check(t, queuedJobs, newClient, func(*App) any { return task{Name: name} }, func(_ *testing.T, crash string, repeats []effects.Repeat) {
		for _, r := range repeats {
			got = append(got, fmt.Sprintf("%s: %s %d %d", crash, r.Effect, r.Want, r.Got))
		}
	})

	return got
}

func TestJobReportsRepeats(t *testing.T) {
	const (
		afterJob      = "the job: POST https://pay.test/charges 1 2"
		afterResponse = "the response to POST https://pay.test/charges: POST https://pay.test/charges 1 2"
	)
	for name, want := range map[string][]string{
		"no key":                               {afterJob},
		"stable key":                           nil,
		"email":                                {"the job: email laravelgo.receipt 1 2"},
		"row":                                  {"the job: row in payments 1 2"},
		"guarded":                              {afterResponse},
		"guarded, with a key":                  nil,
		"guarded in a transaction":             {afterResponse},
		"guarded in a transaction, with a key": nil,
		"one try":                              nil,
		"one error":                            nil,
		"retries for":                          {afterJob},
		"unique":                               {afterJob},
		"debounced":                            {afterJob},
		"deletes itself":                       {afterJob},
		"releases itself":                      {afterJob},
		"fails once":                           {afterJob},
		"dispatches a job":                     {afterJob},
		"no work":                              nil,
	} {
		t.Run(name, func(t *testing.T) {
			if got := jobReports(t, name); !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func TestProcessExplainsWhyItCantFinish(t *testing.T) {
	for _, test := range []struct {
		name string
		job  any
		at   crash.Point
		want string
	}{
		{"fails", task{Name: "always fails"}, crash.Point{}, "failed without a crash, so there is nothing to compare: declined"},
		{"no tries left", task{Name: "needs both tries"}, crash.Point{After: "the job"}, "succeeds normally, but failed after the crash"},
		{"runs out of time", task{Name: "runs out of time"}, crash.Point{}, "failed without a crash"},
		{"never ends", task{Name: "releases forever"}, crash.Point{}, "still on the queue after 1000 tries"},
		{"unknown", unknownTask{}, crash.Point{}, "unknownTask"},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, err := boot(t, newClient, queuedJobs.recoverer)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := process(app, test.job, test.at); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got the error %v, want one with %q", err, test.want)
			}
		})
	}
}

// unknownTask is a job that the application doesn't list.
type unknownTask struct{}

func (unknownTask) Handle(context.Context) error { return nil }

func (unknownTask) JobOptions() queue.Options { return queue.Options{Tries: 3} }

type invoice struct {
	ID int64 `db:"id"`
}

func (invoice) TableName() string { return "once" }

// billInvoice is a job that carries a model, which Laravel reads back from the
// database on each try.
type billInvoice struct {
	Invoice invoice `queue:"model"`
}

func (billInvoice) JobOptions() queue.Options { return queue.Options{Tries: 2} }

func (j billInvoice) Handle(ctx context.Context) error {
	return send(ctx, "POST", fmt.Sprintf("/invoices/%d", j.Invoice.ID), "")
}

func TestJobWithAModel(t *testing.T) {
	var got []string
	check(t, queuedJobs, newClient, func(app *App) any {
		if _, err := db.Exec(app.Context(), "insert into once (id) values (7)"); err != nil {
			t.Fatal(err)
		}
		return billInvoice{invoice{ID: 7}}
	}, func(_ *testing.T, crash string, repeats []effects.Repeat) {
		for _, r := range repeats {
			got = append(got, crash+": "+r.Effect)
		}
	})
	if want := []string{"the job: POST https://pay.test/invoices/{id}"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDispatchNeedsTheUniqueLock(t *testing.T) {
	app, err := boot(t, newClient, queuedJobs.recoverer)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&delivery{}).dispatch(app.Context(), task{Name: "unique"}); err != nil {
		t.Fatal(err)
	}
	if err := (&delivery{}).dispatch(app.Context(), task{Name: "unique"}); err == nil || !strings.Contains(err.Error(), "unique lock") {
		t.Errorf("got the error %v, want one about the unique lock", err)
	}
}

func TestJobNeedsNoDatabase(t *testing.T) {
	Job(t, func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		return laraveltest.New(t, options(), append(with, laraveltest.Env(map[string]string{"DATABASE_URL": ""}))...)
	}, func(*App) any { return task{Name: "stable key"} })
}

func TestJobFailsTheTest(t *testing.T) {
	if name := os.Getenv("ONCEPROOF_SCENARIO"); name != "" {
		Job(t, newClient, func(*App) any {
			if name == "nothing" {
				return nil
			}
			return task{Name: name}
		})
		return
	}

	for _, test := range []struct {
		task   string
		passes bool
		want   []string
	}{
		{"stable key", true, []string{"--- PASS: TestJobFailsTheTest/crash_after_response_1", "HTTP write attempts 2, effects counted 1"}},
		{"no key", false, []string{
			"--- FAIL: TestJobFailsTheTest/crash_after_the_job",
			"onceproof: a crash after the job repeats work",
			"POST https://pay.test/charges   expected 1, got 2",
			"Request: send string(queue.AttemptOf(ctx).ID()) as the Idempotency-Key header.",
			"job_test.go:",
		}},
		{"one try", true, []string{"onceproof: Laravel doesn't run this job again after a crash", "job_test.go:"}},
		{"nothing", false, []string{"onceproof: setup returned nothing to test"}},
		{"no work", true, []string{"onceproof: saw no work that a crash could repeat in the job"}},
		{"own goroutine", false, []string{"--- SKIP: TestJobFailsTheTest/crash_after_response_1", "--- FAIL: TestJobFailsTheTest/crash_after_the_job"}},
		{"recovers", false, []string{"--- FAIL: TestJobFailsTheTest/crash_after_response_1", "recovered from the simulated crash"}},
	} {
		t.Run(test.task, func(t *testing.T) {
			out, err := runProbe(t, "^TestJobFailsTheTest$", "ONCEPROOF_SCENARIO="+test.task)
			if (err == nil) != test.passes {
				t.Errorf("the test ended with %v", err)
			}
			for _, want := range test.want {
				if !strings.Contains(out, want) {
					t.Errorf("the output has no %q", want)
				}
			}
			if t.Failed() {
				t.Logf("%s", out)
			}
		})
	}
}

func TestJobStopsBeforeSetupWhenClientDropsOptions(t *testing.T) {
	if os.Getenv("ONCEPROOF_DROP_OPTIONS") == "1" {
		dropsOptions := func(t testing.TB, _ ...laraveltest.Option) *laraveltest.Client {
			t.Cleanup(func() { t.Log("client cleanup ran") })
			return newClient(t)
		}
		Job(t, dropsOptions, func(*App) any {
			t.Log("job setup ran")
			return task{Name: "stable key"}
		})
		return
	}

	out, err := runProbe(t, "^TestJobStopsBeforeSetupWhenClientDropsOptions$", "ONCEPROOF_DROP_OPTIONS=1")

	if err == nil || !strings.Contains(out, "--- FAIL: TestJobStopsBeforeSetupWhenClientDropsOptions/normal_run") ||
		!strings.Contains(out, "crashes after a response would be missed") || !strings.Contains(out, "laraveltest.New") {
		t.Fatalf("expected a client configuration failure before setup, got %v\n%s", err, out)
	}
	if strings.Count(out, "client cleanup ran") != 1 || strings.Contains(out, "job setup ran") ||
		strings.Contains(out, "crash_after_") || strings.Contains(out, "panic:") {
		t.Errorf("expected only the initial client to start and clean up\n%s", out)
	}
}

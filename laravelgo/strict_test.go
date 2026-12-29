package laravelgo

import (
	"context"
	"maps"
	"os"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/workflow"
)

// A worker persists "started" before charging. On redelivery it must finish
// an interrupted payment even if there is already a row for it.
type collect struct{ Resume bool }

func (collect) JobOptions() queue.Options { return queue.Options{Tries: 3} }

func paymentStatus(ctx context.Context) (string, error) {
	return db.SelectOne[string](ctx, "select note from payments")
}

func (c collect) Handle(ctx context.Context) error {
	status, err := paymentStatus(ctx)
	if err != nil || status == "paid" || status == "started" && !c.Resume {
		return err
	}
	if _, err := db.Exec(ctx, "update payments set note = 'started'"); err != nil {
		return err
	}
	if err := send(ctx, "POST", "/charges", "order-1"); err != nil {
		return err
	}
	if err := send(ctx, "POST", "/receipt", "receipt-1"); err != nil {
		return err
	}
	_, err = db.Exec(ctx, "update payments set note = 'paid'")
	return err
}

type purchase struct{ Resume bool }

func (p purchase) Handle(run *workflow.Run) error {
	return run.Do("collect", collect(p).Handle)
}

func strictClient(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	opts := options()
	opts.Jobs = append(opts.Jobs, collect{})
	opts.Workflows = append(opts.Workflows, purchase{})
	return laraveltest.New(t, opts, append(with, onDatabase, laraveltest.RefreshDatabase)...)
}

func TestStrictLaravel(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_STRICT_LARAVEL"); mode != "" {
		check := StrictJob
		if strings.HasPrefix(mode, "workflow") {
			check = StrictWorkflow
		}
		check(t, strictClient, func(app *App) any {
			switch mode {
			case "unknown":
				return task{Name: "stable key"}
			case "one try":
				return task{Name: "one try"}
			case "workflow email", "workflow trusted email":
				if mode == "workflow trusted email" {
					app.TrustEmailIDs()
				}
				return scenario{Name: "email with the step's key"}
			}
			if err := pay(app.Context(), "pending"); err != nil {
				t.Error(err)
			}
			app.TrustKeys("pay.test")
			app.Snapshot("payment status", func() (string, error) { return paymentStatus(app.Context()) })
			resume := strings.HasSuffix(mode, "resume")
			if strings.HasPrefix(mode, "workflow") {
				return purchase{Resume: resume}
			}
			return collect{Resume: resume}
		})
		return
	}
	missing := []string{
		"--- FAIL: TestStrictLaravel/crash_after_response_1",
		`Snapshot("payment status") differs`,
		"POST https://pay.test/receipt   expected 1, got 0",
	}
	for _, tc := range []struct {
		name string
		pass bool
		want []string
	}{
		{"job partial", false, missing},
		{"job resume", true, []string{"crash_after_response_2"}},
		{"workflow partial", false, missing},
		{"workflow resume", true, []string{"crash_after_response_2"}},
		{"one try", false, []string{"cannot exercise a retry"}},
		{"unknown", false, []string{"declare TrustKeys"}},
		{"workflow email", false, []string{"email laravelgo.receipt   expected 1, got 2"}},
		{"workflow trusted email", true, []string{"crash_after_send_receipt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runProbe(t, "^TestStrictLaravel$", "ONCEPROOF_STRICT_LARAVEL="+tc.name)
			if (err == nil) != tc.pass || strings.Contains(out, "SKIP") || strings.Contains(out, "panic:") {
				t.Fatalf("unexpected result %v\n%s", err, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Fatalf("missing %q\n%s", want, out)
				}
			}
		})
	}
}

// Reading the row verifies that snapshots run after the workflow finishes
// and before Laravel rolls back the test transaction.
func TestStrictWorkflowPersistsPayment(t *testing.T) {
	reads := 0
	StrictWorkflow(t, strictClient, func(app *App) any {
		if err := pay(app.Context(), "pending"); err != nil {
			t.Error(err)
			return nil
		}
		app.TrustKeys("pay.test")
		app.Snapshot("payment status", func() (string, error) {
			reads++
			status, err := paymentStatus(app.Context())
			if err == nil && status != "paid" {
				t.Errorf("got payment status %q, want paid", status)
			}
			return status, err
		})
		return purchase{Resume: true}
	})
	if reads != 4 {
		t.Errorf("read the payment %d times, want a baseline, a step and two replies", reads)
	}
}

// The partial deliveries in TestStrictLaravel lose a receipt without repeating
// anything. Normal mode must still run those replays and call Check on each.
func TestNormalPartialDelivery(t *testing.T) {
	type result struct {
		status string
		writes int
	}
	want := map[result]int{
		{"paid", 2}:    2,
		{"started", 1}: 1,
		{"started", 2}: 1,
	}
	for _, name := range []string{"job", "workflow"} {
		t.Run(name, func(t *testing.T) {
			check, work := Job, any(collect{})
			if name == "workflow" {
				check, work = Workflow, purchase{}
			}
			got := map[result]int{}

			check(t, strictClient, func(app *App) any {
				if err := pay(app.Context(), "pending"); err != nil {
					t.Error(err)
					return nil
				}
				app.Check("record outcome", func() error {
					status, err := paymentStatus(app.Context())
					if err != nil {
						return err
					}
					got[result{status, len(app.HTTP.Sent())}]++
					return nil
				})
				return work
			})

			if !maps.Equal(got, want) {
				t.Errorf("got payment outcomes %v, want %v", got, want)
			}
		})
	}
}

package laravelgo

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/endritv/onceproof/internal/crash"
	"github.com/endritv/onceproof/internal/effects"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/httpclient"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/queue"
	"go.laravel.com/str"
	"go.laravel.com/workflow"
)

// scenario is a workflow that behaves as the entry of scenarios with its name.
type scenario struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

func (s scenario) Handle(run *workflow.Run) error { return scenarios[s.Name](run, s) }

var scenarios = map[string]func(run *workflow.Run, s scenario) error{
	"no key": func(run *workflow.Run, _ scenario) error {
		return run.Do("charge card", func(ctx context.Context) error { return send(ctx, "POST", "/charges", "") })
	},
	"new key each try": func(run *workflow.Run, _ scenario) error {
		return run.Do("charge card", func(ctx context.Context) error { return send(ctx, "POST", "/charges", str.UUID7()) })
	},
	"stable key": func(run *workflow.Run, _ scenario) error {
		return run.Do("charge card", func(ctx context.Context) error {
			return send(ctx, "POST", "/charges", workflow.CurrentStep(ctx).Key)
		})
	},
	"reads only": func(run *workflow.Run, _ scenario) error {
		return run.Do("look up", func(ctx context.Context) error {
			return errors.Join(send(ctx, "GET", "/orders", ""), send(ctx, "HEAD", "/orders", ""), send(ctx, "OPTIONS", "/orders", ""))
		})
	},
	"same put and delete": func(run *workflow.Run, _ scenario) error {
		return run.Do("sync", func(ctx context.Context) error {
			return errors.Join(send(ctx, "PUT", "/orders/1", ""), send(ctx, "DELETE", "/carts/1", ""))
		})
	},
	"put with a new body": func(run *workflow.Run, _ scenario) error {
		return run.Do("sync", func(ctx context.Context) error {
			_, err := httpclient.JSON(map[string]string{"id": str.UUID7()}).Put(ctx, api+"/orders/1")
			return err
		})
	},
	"one address from two steps": func(run *workflow.Run, _ scenario) error {
		for _, name := range []string{"first", "second"} {
			if err := run.Do(name, func(ctx context.Context) error {
				return send(ctx, "POST", "/notify", workflow.CurrentStep(ctx).Key)
			}); err != nil {
				return err
			}
		}
		return nil
	},
	"two unsafe steps": func(run *workflow.Run, _ scenario) error {
		for _, name := range []string{"first", "second"} {
			if err := run.Do(name, func(ctx context.Context) error { return send(ctx, "POST", "/"+name, "") }); err != nil {
				return err
			}
		}
		return nil
	},
	"address that changes, safe": func(run *workflow.Run, s scenario) error {
		return run.Do("tag customer", func(ctx context.Context) error {
			return send(ctx, "POST", "/customers/"+s.Slug+"/tags", workflow.CurrentStep(ctx).Key)
		})
	},
	"address that changes, unsafe": func(run *workflow.Run, s scenario) error {
		return run.Do("tag customer", func(ctx context.Context) error {
			return send(ctx, "POST", "/customers/"+s.Slug+"/tags", "")
		})
	},
	"sleeps and retries": func(run *workflow.Run, _ scenario) error {
		if err := run.Sleep(24 * time.Hour); err != nil {
			return err
		}
		if err := run.Do("flaky", func(ctx context.Context) error {
			if err := send(ctx, "POST", "/flaky", workflow.CurrentStep(ctx).Key); err != nil {
				return err
			}
			if workflow.CurrentStep(ctx).Number == 1 {
				return errors.New("try again")
			}
			return nil
		}); err != nil {
			return err
		}
		return run.Sleep(30 * 24 * time.Hour)
	},
	"steps at once": func(run *workflow.Run, _ scenario) error {
		var tasks []*workflow.Task[int]
		for _, name := range []string{"a", "b"} {
			tasks = append(tasks, run.Go(name, func(ctx context.Context) (int, error) {
				return 0, send(ctx, "POST", "/"+name, workflow.CurrentStep(ctx).Key)
			}))
		}
		for _, task := range tasks {
			if _, err := task.Wait(); err != nil {
				return err
			}
		}
		return nil
	},
	"waits for approval": func(run *workflow.Run, _ scenario) error {
		_, err := run.WaitFor(approval)
		return err
	},
	"approval, then charge": func(run *workflow.Run, _ scenario) error {
		approved, err := run.WaitFor(approval)
		if err != nil || !approved {
			return err
		}
		return run.Do("charge card", func(ctx context.Context) error { return send(ctx, "POST", "/charges", "") })
	},
	"approval in time, then charge": func(run *workflow.Run, _ scenario) error {
		approved, answered, err := run.WaitWithin(approval, 24*time.Hour)
		if err != nil {
			return err
		}
		if !answered {
			return errors.New("timed out")
		}
		return run.Do("charge card", func(ctx context.Context) error {
			return send(ctx, "POST", fmt.Sprintf("/charges/%v", approved), "")
		})
	},
	"two votes, then charge": func(run *workflow.Run, _ scenario) error {
		votes := run.Inbox(workflow.Token[string]("votes"))
		first, err := votes.Next()
		if err != nil {
			return err
		}
		second, err := votes.Next()
		if err != nil {
			return err
		}
		return run.Do("charge card", func(ctx context.Context) error { return send(ctx, "POST", "/"+first+"/"+second, "") })
	},
	"work that can't be seen": func(run *workflow.Run, _ scenario) error {
		if err := run.Do("charge card", func(ctx context.Context) error {
			return send(ctx, "POST", "/charges", workflow.CurrentStep(ctx).Key)
		}); err != nil {
			return err
		}
		if err := run.Sleep(time.Hour); err != nil {
			return err
		}
		if err := run.Do("send text", func(context.Context) error { texts.Add(1); return nil }); err != nil {
			return err
		}
		return run.Do("save payment", func(ctx context.Context) error { return pay(ctx, "paid") })
	},
	"always fails": func(run *workflow.Run, _ scenario) error {
		return run.Do("charge card", func(context.Context) error { return workflow.Fatal(errors.New("card declined")) })
	},
	"fails after a crash": func(run *workflow.Run, _ scenario) error {
		return run.Do("save payment", func(ctx context.Context) error {
			_, err := db.Exec(ctx, "insert into once (id) values (1)")
			return err
		})
	},
	"never ends": func(run *workflow.Run, _ scenario) error {
		return run.Do("poll", func(context.Context) error { return errors.New("not yet") }, workflow.Tries(2*maxAdvances))
	},
	"unsafe email": func(run *workflow.Run, _ scenario) error {
		return run.Do("send receipt", func(ctx context.Context) error { return customer.Send(ctx, receipt{}) })
	},
	"unsafe queued email": func(run *workflow.Run, _ scenario) error {
		return run.Do("send receipt", func(ctx context.Context) error { return customer.Queue(ctx, receipt{}) })
	},
	"email with the step's key": func(run *workflow.Run, _ scenario) error {
		return run.Do("send receipt", func(ctx context.Context) error {
			email, err := keyedReceipt(ctx)
			if err != nil {
				return err
			}
			return customer.SendEmail(ctx, email)
		})
	},
	"queued email with the step's key": func(run *workflow.Run, _ scenario) error {
		return run.Do("send receipt", func(ctx context.Context) error {
			email, err := keyedReceipt(ctx)
			if err != nil {
				return err
			}
			return customer.QueueEmail(ctx, email)
		})
	},
	"emails without an ID": func(run *workflow.Run, _ scenario) error {
		return run.Do("send receipt", func(ctx context.Context) error {
			email, err := keyedReceipt(ctx)
			if err != nil {
				return err
			}
			email.ID = ""
			return customer.SendEmail(ctx, email)
		})
	},
	"unsafe row": func(run *workflow.Run, _ scenario) error {
		return run.Do("save payment", func(ctx context.Context) error { return pay(ctx, "paid") })
	},
	"everything twice": func(run *workflow.Run, _ scenario) error {
		return run.Do("all", func(ctx context.Context) error {
			return errors.Join(send(ctx, "POST", "/charges", ""), customer.Send(ctx, receipt{}), pay(ctx, "paid"))
		})
	},
	"guarded": func(run *workflow.Run, _ scenario) error {
		return run.Do("charge card", func(ctx context.Context) error { return chargeOnce(ctx, "order", "/charges", "") })
	},
	"guarded, with a key": func(run *workflow.Run, _ scenario) error {
		return run.Do("charge card", func(ctx context.Context) error {
			return chargeOnce(ctx, "order", "/charges", workflow.CurrentStep(ctx).Key)
		})
	},
	"guarded, address that changes": func(run *workflow.Run, s scenario) error {
		return run.Do("charge card", func(ctx context.Context) error {
			return errors.Join(chargeOnce(ctx, "a", "/customers/"+s.Slug+"/charges", ""), chargeOnce(ctx, "b", "/invoices", ""))
		})
	},
	"guarded in a transaction": func(run *workflow.Run, _ scenario) error {
		return run.Do("charge card", func(ctx context.Context) error { return chargeInTransaction(ctx, "") })
	},
	"guarded in a transaction, with a key": func(run *workflow.Run, _ scenario) error {
		return run.Do("charge card", func(ctx context.Context) error {
			return chargeInTransaction(ctx, workflow.CurrentStep(ctx).Key)
		})
	},
	"guarded, steps at once": func(run *workflow.Run, _ scenario) error {
		var tasks []*workflow.Task[int]
		for _, name := range []string{"a", "b", "c"} {
			tasks = append(tasks, run.Go(name, func(ctx context.Context) (int, error) {
				return 0, chargeOnce(ctx, name, "/"+name, "")
			}))
		}
		for _, task := range tasks {
			if _, err := task.Wait(); err != nil {
				return err
			}
		}
		return nil
	},
	"charge, then look up": func(run *workflow.Run, _ scenario) error {
		return run.Do("charge card", func(ctx context.Context) error {
			return errors.Join(send(ctx, "POST", "/charges", ""), send(ctx, "GET", "/orders", ""))
		})
	},
	"request outside a step": func(run *workflow.Run, _ scenario) error {
		if err := run.Do("look up", func(ctx context.Context) error { return send(ctx, "GET", "/orders", "") }); err != nil {
			return err
		}
		return send(run, "POST", "/notify", "")
	},
	"own goroutine": func(run *workflow.Run, _ scenario) error {
		return run.Do("charge card", func(ctx context.Context) error {
			done := make(chan error)
			go func() { done <- send(ctx, "POST", "/charges", workflow.CurrentStep(ctx).Key) }()
			return errors.Join(<-done, chargeOnce(ctx, "order", "/invoices", ""))
		})
	},
	"recovers": func(run *workflow.Run, _ scenario) error {
		return run.Do("charge card", func(ctx context.Context) error {
			defer func() { _ = recover() }()
			return chargeOnce(ctx, "order", "/charges", "")
		})
	},
	"no steps": func(*workflow.Run, scenario) error { return nil },
}

const approval = workflow.Token[bool]("approval")

// texts counts the messages of an SDK that onceproof can't see.
var texts atomic.Int64

// api is the payment provider's address, a real server in TestWorkerProcess.
var api = cmp.Or(os.Getenv("ONCEPROOF_API"), "https://pay.test")

// send makes one request, with key as its idempotency key unless it's empty.
func send(ctx context.Context, method, path, key string) error {
	request := httpclient.Header("Accept", "application/json")
	if key != "" {
		request = request.Header("Idempotency-Key", key)
	}
	_, err := request.Send(ctx, method, api+path)

	return err
}

type receipt struct{}

func (receipt) Build(context.Context) mail.Message {
	return mail.Message{Subject: "Receipt", Text: "Thanks"}
}

var customer = mail.To(mail.Address{Email: "customer@example.test"})

// keyedReceipt returns a receipt that has the same ID each time its step runs.
func keyedReceipt(ctx context.Context) (*mail.Email, error) {
	email, err := customer.Render(ctx, receipt{})
	if err != nil {
		return nil, err
	}
	email.ID = workflow.CurrentStep(ctx).Key

	return email, nil
}

func pay(ctx context.Context, note string) error {
	_, err := db.Exec(ctx, "insert into payments (note) values (?)", note)
	return err
}

// chargeOnce charges an order that isn't marked as paid, then marks it. The
// whole of it is safe to repeat, but a crash between the two isn't.
func chargeOnce(ctx context.Context, order, path, key string) error {
	paid, err := db.Table("payments").Where("note", "=", order).Exists(ctx)
	if err != nil || paid {
		return err
	}
	if err := send(ctx, "POST", path, key); err != nil {
		return err
	}

	return pay(ctx, order)
}

// chargeInTransaction marks an order as paid before it charges, in a
// transaction that a crash rolls back.
func chargeInTransaction(ctx context.Context, key string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		paid, err := db.Table("payments").Where("note", "=", "order").Exists(ctx)
		if err != nil || paid {
			return err
		}
		if err := pay(ctx, "order"); err != nil {
			return err
		}

		return send(ctx, "POST", "/charges", key)
	})
}

func options() laravel.Options {
	return laravel.Options{
		Drivers:   []db.Driver{sqlite.Driver, postgres.Driver, mysql.Driver},
		Workflows: []any{scenario{}},
		Jobs:      []any{task{}, billInvoice{}},
		Migrations: []db.Migration{
			{Name: "create_test_tables", Run: func(ctx context.Context) error {
				_, once := db.Exec(ctx, "create table once (id integer primary key)")
				_, payments := db.Exec(ctx, "create table payments (note varchar(100))")
				return errors.Join(once, payments)
			}},
			{Name: "create_balances", Run: func(ctx context.Context) error {
				_, err := db.Exec(ctx, "create table balances (amount integer not null)")
				return err
			}},
			{Name: "create_workflow_tables", Run: workflow.CreateTables},
			{Name: "create_queue_tables", Run: queue.CreateTables},
		},
	}
}

// onDatabase uses the database in ONCEPROOF_DATABASE, or SQLite in memory.
var onDatabase = laraveltest.Env(map[string]string{"DATABASE_URL": cmp.Or(os.Getenv("ONCEPROOF_DATABASE"), "sqlite::memory:")})

func newClient(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	return laraveltest.New(t, options(), append(with, onDatabase, laraveltest.RefreshDatabase)...)
}

// reports runs the scenario and returns what check reported, a line
// for each repeat. The setups run before each run of the workflow.
func reports(t *testing.T, name string, setups ...func(app *App)) []string {
	t.Helper()

	var got []string
	check(t, workflows, newClient, func(app *App) any {
		for _, setup := range setups {
			setup(app)
		}
		return scenario{Name: name, Slug: app.Faker().Unique().Slug()}
	}, func(_ *testing.T, crash string, repeats []effects.Repeat) {
		for _, r := range repeats {
			got = append(got, fmt.Sprintf("%s: %s %d %d", crash, r.Effect, r.Want, r.Got))
		}
	})

	return got
}

func TestWorkflowReportsRepeats(t *testing.T) {
	for _, test := range []struct {
		scenario string
		want     []string
	}{
		{"no key", []string{`the step "charge card": POST https://pay.test/charges 1 2`}},
		{"new key each try", []string{`the step "charge card": POST https://pay.test/charges 1 2`}},
		{"stable key", nil},
		{"reads only", nil},
		{"same put and delete", nil},
		{"put with a new body", []string{`the step "sync": PUT https://pay.test/orders/{id} 1 2`}},
		{"one address from two steps", nil},
		{"two unsafe steps", []string{
			`the step "first": POST https://pay.test/first 1 2`,
			`the step "second": POST https://pay.test/second 1 2`,
		}},
		{"address that changes, safe", nil},
		{"address that changes, unsafe", []string{`the step "tag customer": POST https://pay.test/... 1 2`}},
		{"sleeps and retries", nil},
		{"steps at once", nil},
		{"unsafe email", []string{`the step "send receipt": email laravelgo.receipt 1 2`}},
		{"unsafe queued email", []string{`the step "send receipt": email laravelgo.receipt 1 2`}},
		{"email with the step's key", nil},
		{"queued email with the step's key", nil},
		{"emails without an ID", []string{`the step "send receipt": email laravelgo.receipt 1 2`}},
		{"unsafe row", []string{`the step "save payment": row in payments 1 2`}},
		{"guarded", []string{"the response to POST https://pay.test/charges: POST https://pay.test/charges 1 2"}},
		{"guarded, with a key", nil},
		{"guarded, address that changes", []string{
			"the response to POST https://pay.test/invoices: POST https://pay.test/invoices 1 2",
			"the response to POST https://pay.test/...: POST https://pay.test/... 1 2",
		}},
		{"guarded in a transaction", []string{"the response to POST https://pay.test/charges: POST https://pay.test/charges 1 2"}},
		{"guarded in a transaction, with a key", nil},
		{"guarded, steps at once", []string{
			"the response to POST https://pay.test/a: POST https://pay.test/a 1 2",
			"the response to POST https://pay.test/b: POST https://pay.test/b 1 2",
			"the response to POST https://pay.test/c: POST https://pay.test/c 1 2",
		}},
		{"request outside a step", []string{"the response to POST https://pay.test/notify: POST https://pay.test/notify 1 2"}},
		{"own goroutine", []string{"the response to POST https://pay.test/invoices: POST https://pay.test/invoices 1 2"}},
	} {
		t.Run(test.scenario, func(t *testing.T) {
			// Steps that run at once crash in any order.
			got := reports(t, test.scenario)
			slices.Sort(got)
			slices.Sort(test.want)
			if !slices.Equal(got, test.want) {
				t.Errorf("got  %q\nwant %q", got, test.want)
			}
		})
	}
}

// TestRowsThatSetupAddsDontCount seeds rows, which are the same in every run.
func TestRowsThatSetupAddsDontCount(t *testing.T) {
	seed := func(app *App) {
		if err := errors.Join(pay(app.Context(), "a"), pay(app.Context(), "b")); err != nil {
			t.Error(err)
		}
	}
	if got, want := reports(t, "unsafe row", seed), []string{`the step "save payment": row in payments 1 2`}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestWorkflowsKeptInTheDatabase checks that Laravel's own rows raise no
// alarm.
func TestWorkflowsKeptInTheDatabase(t *testing.T) {
	inDatabase := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		return newClient(t, append(with, laraveltest.Env(map[string]string{"WORKFLOW_STORE": "database"}))...)
	}
	Workflow(t, inDatabase, func(*App) any { return scenario{Name: "sleeps and retries"} })
}

func TestCount(t *testing.T) {
	count := func(app *App) {
		app.Count("receipts", func() int { return len(app.Mail.Emails()) })
		app.Count("always three", func() int { return 3 })
	}
	want := []string{`the step "send receipt": email laravelgo.receipt 1 2`, `the step "send receipt": receipts 1 2`}
	if got := reports(t, "unsafe email", count); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResume(t *testing.T) {
	for _, test := range []struct {
		scenario string
		answer   func(app *App)
		want     string
	}{
		{"approval, then charge", func(app *App) { app.Resume(approval, true) }, "POST https://pay.test/charges"},
		{"approval, then charge", func(app *App) { app.Resume(approval, false) }, ""},
		{"approval in time, then charge", func(app *App) { app.Resume(approval, true) }, "POST https://pay.test/charges/true"},
		{"two votes, then charge", func(app *App) {
			app.Resume(workflow.Token[string]("votes"), "yes")
			app.Resume(workflow.Token[string]("votes"), "no")
		}, "POST https://pay.test/yes/no"},
	} {
		for _, store := range []string{"memory", "database"} {
			t.Run(test.scenario+"/"+store, func(t *testing.T) {
				app, err := boot(t, func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
					return newClient(t, append(with, laraveltest.Env(map[string]string{"WORKFLOW_STORE": store}))...)
				}, workflows.recoverer)
				if err != nil {
					t.Fatal(err)
				}
				test.answer(app)
				if _, err := drive(app, scenario{Name: test.scenario}, crash.Point{}); err != nil && test.want != "" {
					t.Fatal(err)
				}
				var sent []string
				for _, request := range app.HTTP.Sent() {
					sent = append(sent, request.Method+" "+request.URL)
				}
				if got := strings.Join(sent, ", "); got != test.want {
					t.Errorf("sent %q, want %q", got, test.want)
				}
			})
		}
	}
}

// TestCrashAfterResume checks that the work after a wait is crashed too, and
// that every run gets the answer.
func TestCrashAfterResume(t *testing.T) {
	got := reports(t, "approval, then charge", func(app *App) { app.Resume(approval, true) })
	if want := []string{`the step "charge card": POST https://pay.test/charges 1 2`}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResumeWithoutAnAnswer(t *testing.T) {
	for _, test := range []struct {
		scenario string
		answer   func(app *App)
		want     string
	}{
		{"approval, then charge", func(*App) {}, `waits for "approval"`},
		{"approval in time, then charge", func(*App) {}, `waits for "approval"`},
		{"two votes, then charge", func(app *App) { app.Resume(workflow.Token[string]("votes"), "yes") }, `waits for "votes"`},
		{"approval, then charge", func(app *App) { app.Resume(workflow.Token[any]("approval"), any(make(chan int))) }, "approval"},
	} {
		t.Run(test.scenario, func(t *testing.T) {
			app, err := boot(t, newClient, workflows.recoverer)
			if err != nil {
				t.Fatal(err)
			}
			test.answer(app)
			if _, err := drive(app, scenario{Name: test.scenario}, crash.Point{}); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got the error %v, want one with %q", err, test.want)
			}
		})
	}
}

func TestStepsWithoutWork(t *testing.T) {
	for _, test := range []struct {
		scenario string
		setup    func(app *App)
		want     []string
	}{
		{"work that can't be seen", func(*App) {}, []string{"send text"}},
		{"work that can't be seen", func(app *App) { app.Count("text", func() int { return int(texts.Load()) }) }, nil},
		{"reads only", func(*App) {}, []string{"look up"}},
		{"guarded", func(*App) {}, nil},
		{"email with the step's key", func(*App) {}, nil},
		{"steps at once", func(*App) {}, nil},
		{"sleeps and retries", func(*App) {}, nil},
	} {
		for _, store := range []string{"memory", "database"} {
			t.Run(test.scenario+"/"+store, func(t *testing.T) {
				app, err := boot(t, func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
					return newClient(t, append(with, laraveltest.Env(map[string]string{"WORKFLOW_STORE": store}))...)
				}, workflows.recoverer)
				if err != nil {
					t.Fatal(err)
				}
				test.setup(app)
				if _, err := drive(app, scenario{Name: test.scenario}, crash.Point{}); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(app.unseen, test.want) {
					t.Errorf("saw no work in %q, want %q", app.unseen, test.want)
				}
			})
		}
	}
}

func TestAllow(t *testing.T) {
	for _, test := range []struct {
		name  string
		allow []string
		want  []string
	}{
		{"one", []string{"email laravelgo.receipt"}, []string{`the step "all": POST https://pay.test/charges 1 2`, `the step "all": row in payments 1 2`}},
		{"all", []string{"email laravelgo.receipt", "POST https://pay.test/charges", "row in payments"}, nil},
		{"something else", []string{"row in orders"}, []string{`the step "all": POST https://pay.test/charges 1 2`, `the step "all": email laravelgo.receipt 1 2`, `the step "all": row in payments 1 2`}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := reports(t, "everything twice", func(app *App) {
				for _, effect := range test.allow {
					app.Allow(effect)
				}
			})
			if !slices.Equal(got, test.want) {
				t.Errorf("got  %q\nwant %q", got, test.want)
			}
		})
	}
}

// TestDriveExplainsWhyItCantFinish covers the runs that onceproof can't judge.
func TestDriveExplainsWhyItCantFinish(t *testing.T) {
	for _, test := range []struct{ scenario, crashAfter, want string }{
		{"waits for approval", "", `waits for "approval"`},
		{"always fails", "", "card declined"},
		{"fails after a crash", "save payment", "after the crash"},
		{"stable key", "another step", `never reached the step "another step"`},
		{"no steps", "", "has no steps"},
		{"never ends", "", "still running"},
	} {
		t.Run(test.scenario, func(t *testing.T) {
			app, err := boot(t, newClient, workflows.recoverer)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := drive(app, scenario{Name: test.scenario}, crash.Point{After: test.crashAfter}); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got the error %v, want one with %q", err, test.want)
			}
		})
	}
}

func TestDriveRefusesAWorkflowTheAppDoesntKnow(t *testing.T) {
	app, err := boot(t, newClient, workflows.recoverer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drive(app, 42, crash.Point{}); err == nil {
		t.Error("got no error")
	}
}

func TestBootNeedsACleanDatabase(t *testing.T) {
	keepsRows := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		return laraveltest.New(t, options(), append(with, onDatabase)...)
	}
	if _, err := boot(t, keepsRows, workflows.recoverer); err == nil || !strings.Contains(err.Error(), "RefreshDatabase") {
		t.Errorf("got the error %v, want one that names RefreshDatabase", err)
	}
}

func TestBootNeedsItsOptions(t *testing.T) {
	dropsOptions := func(t testing.TB, _ ...laraveltest.Option) *laraveltest.Client { return newClient(t) }
	if _, err := boot(t, dropsOptions, workflows.recoverer); err == nil || !strings.Contains(err.Error(), "options") {
		t.Errorf("got the error %v, want one about the options", err)
	}
}

// TestCrashKeepsTheApplicationsClient checks that the crash comes on top of
// the application's own changes to its HTTP client.
func TestCrashKeepsTheApplicationsClient(t *testing.T) {
	customized := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		own := options()
		own.HTTP = func(client *httpclient.Client) *httpclient.Client { return client.Header("X-Shop", "1") }
		return laraveltest.New(t, own, append(with, onDatabase, laraveltest.RefreshDatabase)...)
	}
	var apps []*App
	Workflow(t, customized, func(app *App) any {
		apps = append(apps, app)
		return scenario{Name: "stable key"}
	})
	for _, app := range apps {
		for _, request := range app.HTTP.Sent() {
			if request.Header.Get("X-Shop") != "1" {
				t.Error("a request lacks the application's own header")
			}
		}
	}
	if len(apps) != 3 || len(apps[2].HTTP.Sent()) != 2 {
		t.Errorf("got %d runs, want 3 with the crash after the response last", len(apps))
	}
}

// TestReadsGetNoTurn checks that the response to a read isn't taken for the
// response to the request before it.
func TestReadsGetNoTurn(t *testing.T) {
	app, err := boot(t, newClient, workflows.recoverer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drive(app, scenario{Name: "charge, then look up"}, crash.Point{}); err != nil {
		t.Fatal(err)
	}
	if got := app.worker.Turns().Len(); got != 1 {
		t.Errorf("got %d responses to crash after, want 1", got)
	}
}

// TestRedirectedRequests covers a response that has another address than the
// request that changed something.
func TestRedirectedRequests(t *testing.T) {
	redirect := func(app *App) {
		app.HTTP.Respond("pay.test/charges", httpclienttest.Status(http.StatusSeeOther).WithHeader("Location", "/receipt"))
	}
	want := []string{"the response to POST https://pay.test/charges: POST https://pay.test/charges 1 2"}
	if got := reports(t, "guarded", redirect); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestWorkflowNeedsNoDatabase(t *testing.T) {
	noDatabase := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		return laraveltest.New(t, laravel.Options{Workflows: []any{scenario{}}}, append(with, laraveltest.Env(map[string]string{"DATABASE_URL": ""}))...)
	}
	Workflow(t, noDatabase, func(*App) any { return scenario{Name: "stable key"} })
}

func TestWorkflowPassesASafeWorkflow(t *testing.T) {
	Workflow(t, newClient, func(*App) any { return scenario{Name: "stable key"} })
}

func TestAdvice(t *testing.T) {
	var repeats []effects.Repeat
	for _, effect := range []string{"POST https://pay.test/a", "email mails.Receipt", "row in payments"} {
		repeats = append(repeats, effects.Repeat{Effect: effect, Want: 1, Got: 2})
	}
	want := `onceproof: a crash after the step "pay" repeats work
  POST https://pay.test/a   expected 1, got 2
  email mails.Receipt   expected 1, got 2
  row in payments   expected 1, got 2
  Request: send workflow.CurrentStep(ctx).Key as the Idempotency-Key header.
  Email: render it, set its ID to workflow.CurrentStep(ctx).Key and send it with SendEmail. That only helps if your email provider honours the ID, as Resend does. Otherwise accept the repeat with app.Allow.
  Row: insert it only if it isn't there yet, with workflow.CurrentStep(ctx).Key in a unique column.`
	if got := effects.Describe(`the step "pay"`, repeats, advice(workflows.key)); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestWorkflowFailsTheTest runs an unsafe workflow in a child process,
// because a failure here would fail this test too.
func TestWorkflowFailsTheTest(t *testing.T) {
	if name := os.Getenv("ONCEPROOF_SCENARIO"); name != "" {
		Workflow(t, newClient, func(*App) any { return scenario{Name: strings.TrimSuffix(name, ", passes")} })
		return
	}

	for _, test := range []struct {
		scenario string
		want     []string
	}{
		{"stable key", nil},
		{"no key", []string{
			"--- FAIL: TestWorkflowFailsTheTest/crash_after_charge_card",
			`onceproof: a crash after the step "charge card" repeats work`,
			"POST https://pay.test/charges   expected 1, got 2",
			"Request: send workflow.CurrentStep(ctx).Key as the Idempotency-Key header.",
			"workflow_test.go:",
		}},
		{"guarded", []string{
			"--- FAIL: TestWorkflowFailsTheTest/crash_after_response_1",
			"onceproof: a crash after the response to POST https://pay.test/charges repeats work",
			"workflow_test.go:",
		}},
		{"own goroutine", []string{
			"--- SKIP: TestWorkflowFailsTheTest/crash_after_response_1",
			"onceproof: can't crash after the response to POST https://pay.test/charges",
			"--- FAIL: TestWorkflowFailsTheTest/crash_after_response_2",
		}},
		{"recovers", []string{"--- FAIL: TestWorkflowFailsTheTest/crash_after_response_1", "recovered from the simulated crash"}},
		{"waits for approval", []string{"--- FAIL: TestWorkflowFailsTheTest/normal_run", `onceproof: the workflow waits for "approval"`, "app.Resume"}},
		{"reads only, passes", []string{`onceproof: saw no work that a crash could repeat in the step "look up"`, "workflow_test.go:"}},
	} {
		t.Run(test.scenario, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestWorkflowFailsTheTest$", "-test.v")
			cmd.Env = append(os.Environ(), "ONCEPROOF_SCENARIO="+test.scenario)
			out, err := cmd.CombinedOutput()
			if passes := test.want == nil || strings.HasSuffix(test.scenario, ", passes"); (err == nil) != passes {
				t.Errorf("the test ended with %v", err)
			}
			for _, want := range test.want {
				if !strings.Contains(string(out), want) {
					t.Errorf("the output has no %q", want)
				}
			}
			if t.Failed() {
				t.Logf("%s", out)
			}
		})
	}
}

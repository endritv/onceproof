package onceproof

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/httpclient"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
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
		_, err := run.WaitFor(workflow.Token[bool]("approval"))
		return err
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
	"no steps": func(*workflow.Run, scenario) error { return nil },
}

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

func options() laravel.Options {
	return laravel.Options{
		Drivers:   []db.Driver{sqlite.Driver},
		Workflows: []any{scenario{}},
		Migrations: []db.Migration{
			{Name: "create_test_tables", Run: func(ctx context.Context) error {
				_, once := db.Exec(ctx, "create table once (id integer primary key)")
				_, payments := db.Exec(ctx, "create table payments (note varchar(100))")
				return errors.Join(once, payments)
			}},
			{Name: "create_workflow_tables", Run: workflow.CreateTables},
		},
	}
}

var onSQLite = laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"})

func newClient(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	return laraveltest.New(t, options(), append(with, onSQLite, laraveltest.RefreshDatabase)...)
}

// reports runs the scenario and returns what checkWorkflow reported, a line
// for each repeat. The setups run before each run of the workflow.
func reports(t *testing.T, name string, setups ...func(app *App)) []string {
	t.Helper()

	var got []string
	checkWorkflow(t, newClient, func(app *App) any {
		for _, setup := range setups {
			setup(app)
		}
		return scenario{Name: name, Slug: app.Faker().Unique().Slug()}
	}, func(_ *testing.T, crash string, repeats []repeat) {
		for _, r := range repeats {
			got = append(got, fmt.Sprintf("%s: %s %d %d", crash, r.effect, r.want, r.got))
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
		{"unsafe email", []string{`the step "send receipt": email onceproof.receipt 1 2`}},
		{"unsafe queued email", []string{`the step "send receipt": email onceproof.receipt 1 2`}},
		{"email with the step's key", nil},
		{"queued email with the step's key", nil},
		{"emails without an ID", []string{`the step "send receipt": email onceproof.receipt 1 2`}},
		{"unsafe row", []string{`the step "save payment": row in payments 1 2`}},
	} {
		t.Run(test.scenario, func(t *testing.T) {
			if got := reports(t, test.scenario); !slices.Equal(got, test.want) {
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
	want := []string{`the step "send receipt": email onceproof.receipt 1 2`, `the step "send receipt": receipts 1 2`}
	if got := reports(t, "unsafe email", count); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAllow(t *testing.T) {
	for _, test := range []struct {
		name  string
		allow []string
		want  []string
	}{
		{"one", []string{"email onceproof.receipt"}, []string{`the step "all": POST https://pay.test/charges 1 2`, `the step "all": row in payments 1 2`}},
		{"all", []string{"email onceproof.receipt", "POST https://pay.test/charges", "row in payments"}, nil},
		{"something else", []string{"row in orders"}, []string{`the step "all": POST https://pay.test/charges 1 2`, `the step "all": email onceproof.receipt 1 2`, `the step "all": row in payments 1 2`}},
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
			app, err := boot(t, newClient)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := drive(app, scenario{Name: test.scenario}, test.crashAfter); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got the error %v, want one with %q", err, test.want)
			}
		})
	}
}

func TestDriveRefusesAWorkflowTheAppDoesntKnow(t *testing.T) {
	app, err := boot(t, newClient)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drive(app, 42, ""); err == nil {
		t.Error("got no error")
	}
}

func TestBootNeedsACleanDatabase(t *testing.T) {
	keepsRows := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		return laraveltest.New(t, options(), append(with, onSQLite)...)
	}
	if _, err := boot(t, keepsRows); err == nil || !strings.Contains(err.Error(), "RefreshDatabase") {
		t.Errorf("got the error %v, want one that names RefreshDatabase", err)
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

func TestDescribe(t *testing.T) {
	const (
		header = "onceproof: a crash after the step \"pay\" repeats work\n"
		key    = "\n  Request: send workflow.CurrentStep(ctx).Key as the Idempotency-Key header."
		email  = "\n  Email: render it, set its ID to workflow.CurrentStep(ctx).Key and send it with SendEmail. That only helps if your email provider honours the ID, as Resend does. Otherwise accept the repeat with app.Allow."
		row    = "\n  Row: insert it only if it isn't there yet, with workflow.CurrentStep(ctx).Key in a unique column."
	)
	for _, test := range []struct {
		name    string
		repeats []repeat
		want    string
	}{
		{"one advice for two requests", []repeat{{"POST https://pay.test/a", 1, 2}, {"POST https://pay.test/b", 0, 1}},
			"  POST https://pay.test/a   expected 1, got 2\n  POST https://pay.test/b   expected 0, got 1" + key},
		{"every kind", []repeat{{"POST https://pay.test/a", 1, 2}, {"email mails.Receipt", 1, 2}, {"row in payments", 1, 2}},
			"  POST https://pay.test/a   expected 1, got 2\n  email mails.Receipt   expected 1, got 2\n  row in payments   expected 1, got 2" + key + email + row},
		{"no advice for a custom count", []repeat{{"text message", 1, 2}}, "  text message   expected 1, got 2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := describe(`the step "pay"`, test.repeats); got != header+test.want {
				t.Errorf("got\n%s\nwant\n%s", got, header+test.want)
			}
		})
	}
}

// TestWorkflowFailsTheTest runs an unsafe workflow in a child process,
// because a failure here would fail this test too.
func TestWorkflowFailsTheTest(t *testing.T) {
	if name := os.Getenv("ONCEPROOF_SCENARIO"); name != "" {
		Workflow(t, newClient, func(*App) any { return scenario{Name: name} })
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
		{"waits for approval", []string{"--- FAIL: TestWorkflowFailsTheTest/normal_run", `onceproof: the workflow waits for "approval"`}},
	} {
		t.Run(test.scenario, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestWorkflowFailsTheTest$", "-test.v")
			cmd.Env = append(os.Environ(), "ONCEPROOF_SCENARIO="+test.scenario)
			out, err := cmd.CombinedOutput()
			if (err != nil) != (test.want != nil) {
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

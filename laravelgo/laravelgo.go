// Package laravelgo tests that Laravel Go workflows and jobs survive a crash.
//
// A worker can stop after a step or a job has done its work but before Laravel
// saves that. Laravel then runs it again, and work that isn't protected happens
// twice, such as charging a card. [Workflow] and [Job] make that happen in a
// test, and fail the test when a crash repeats work.
package laravelgo

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/endritv/onceproof/internal/crash"
	"github.com/endritv/onceproof/internal/effects"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/httpclient"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/workflow"
)

// App is the application under test. Every run gets a new one, with an empty
// database and its own fakes.
type App struct {
	// Client is the application's test client, for seeding data with
	// factories and seeders.
	*laraveltest.Client
	// HTTP answers and records the application's outgoing requests. A request
	// without a matching response gets an empty 200 OK.
	HTTP *httpclienttest.Fake
	// Mail records the emails the application sends and queues.
	Mail *mailtest.Fake

	snapshots             effects.Snapshots
	strict, trustEmailIDs bool
	checks                effects.Checks
	httpLog               effects.RequestLog
	t                     *testing.T
	counts                map[string]func() int
	allowed               map[string]bool
	answers               map[string][]any
	worker                *crash.Worker

	// counted is what had happened when the last step was saved, and unseen
	// names the steps in which nothing did.
	counted map[string]int
	unseen  []string

	// mu guards answered, the requests whose response was seen, by their
	// position in HTTP.Sent.
	mu       sync.Mutex
	answered map[int]bool
}

// Check registers a read-only assertion in setup. It runs after the normal
// workflow or retryable job and after each successful replay, while the
// test database is still available. Use it to verify updates to existing rows.
func (a *App) Check(name string, check func() error) {
	a.checks.Add(name, check)
}

// Snapshot compares a stable string read from final state with the normal
// run. The callback can query the test database before rollback. Only its
// name is reported on mismatch.
func (a *App) Snapshot(name string, read func() (string, error)) {
	a.snapshots.Add(name, read)
}

// TrustEmailIDs declares that the email provider deduplicates messages by ID
// for the full retry window. Strict checks count every email by default.
func (a *App) TrustEmailIDs() { a.trustEmailIDs = true }

// Count checks something that onceproof doesn't count by itself, such as calls
// to a third-party SDK. count returns how often it has happened so far in this
// run, and name is what the report calls it. onceproof also calls count between
// the workflow's steps. Use a name distinct from automatic effects.
// Call Count from the setup goroutine. A blank name, nil callback or
// repeated name fails the current subtest immediately.
//
//	texts := smstest.New(app)
//	app.Count("text message", func() int { return len(texts.Sent()) })
func (a *App) Count(name string, count func() int) {
	a.t.Helper()
	if strings.TrimSpace(name) == "" {
		a.t.Fatal("onceproof: Count needs a nonblank name")
	}
	if count == nil {
		a.t.Fatalf("onceproof: Count(%q) needs a callback", name)
	}
	if _, exists := a.counts[name]; exists {
		a.t.Fatalf("onceproof: Count(%q) was registered twice", name)
	}
	a.counts[name] = count
}

// CheckKeys fails the test if writes with the same method, target and
// Idempotency-Key have different bodies in one run. It compares bytes, so
// even a change in JSON whitespace counts. Call it in setup.
func (a *App) CheckKeys() { a.httpLog.CheckKeys() }

// TrustKeys declares that the provider honours Idempotency-Key for the
// entire retry window. Call it in setup with an exact host such as
// "pay.test" or "pay.test:8443". Host matching ignores case and includes
// the port. Use IgnoreKeys instead for providers that ignore the header.
func (a *App) TrustKeys(host string) { a.httpLog.TrustKeys(host) }

// IgnoreKeys models a provider that ignores Idempotency-Key. Call it in
// setup with a URL host such as "pay.test" or "pay.test:8443". The host
// must match exactly including any port, ignoring case. CheckKeys skips
// this host. Identical PUT and DELETE requests still count once.
func (a *App) IgnoreKeys(host string) { a.httpLog.IgnoreKeys(host) }

// Allow accepts that a crash repeats effect, because that's known to be safe.
// Copy effect from the report, without its counts:
//
//	app.Allow("POST https://hooks.slack.com/services")
//	app.Allow("email mails.OrderShipped")
//	app.Allow("row in audit_logs")
func (a *App) Allow(effect string) {
	a.allowed[effect] = true
}

// Resume answers a workflow that waits for token, as [workflow.Resume] does
// when a person approves something or a webhook arrives. The workflow gets
// value when it waits. Call Resume once for each value that it reads from an
// inbox:
//
//	app.Resume(workflows.Approval(order.ID), true)
func (a *App) Resume[T any](token workflow.Token[T], value T) {
	a.answers[string(token)] = append(a.answers[string(token)], value)
}

// Workflow fails the test when a crash makes a workflow repeat work.
//
// It runs the workflow once normally. Then it runs it again for each step,
// crashing after that step's work and before Laravel saves the result, and
// for each response, crashing before the step can act on it. Each time it
// compares what the two runs did: the HTTP requests they sent, except those
// that only read, the emails, the rows they added to the default database, and
// anything added with [App.Count].
//
// A crash is a panic, so that database transactions roll back. Workflow can't
// crash after a request that a step sends from a goroutine of its own, and
// skips that part of the test.
//
// Pass the application's own function for creating test clients as newClient,
// such as the starter application's tests.New. It must pass the options it
// receives on to [laraveltest.New], and use [laraveltest.RefreshDatabase] if
// the application has a database. setup prepares each run and returns the workflow to start:
//
//	func TestCheckoutSurvivesACrash(t *testing.T) {
//		laravelgo.Workflow(t, tests.New, func(app *laravelgo.App) any {
//			order := app.Create(factories.Order)
//			app.HTTP.Respond("api.stripe.com/*", httpclienttest.JSON(charge))
//
//			return workflows.Checkout{OrderID: order.ID}
//		})
//	}
//
// Return a workflow made from the seeded data, not from fixed IDs, because
// PostgreSQL gives the same row a new ID in each run.
func Workflow(t *testing.T, newClient func(testing.TB, ...laraveltest.Option) *laraveltest.Client, setup func(app *App) any) {
	t.Helper()

	check(t, workflows, newClient, setup, workflows.report)
}

// StrictWorkflow adds missing-effect, skipped-replay and provider checks
// to [Workflow]. Declare [App.TrustKeys] or [App.IgnoreKeys] for repeated
// HTTP keys and [App.TrustEmailIDs] if mail delivery honours the ID.
func StrictWorkflow(t *testing.T, newClient func(testing.TB, ...laraveltest.Option) *laraveltest.Client, setup func(app *App) any) {
	t.Helper()
	k := workflows
	k.strict = true
	check(t, k, newClient, setup, k.report)
}

// kind is a kind of work that Laravel runs again after a crash.
type kind struct {
	strict bool
	// label is the format of a piece of work in a report.
	label string
	// key is the code for something that stays the same when the work runs
	// again.
	key string
	// recoverer starts the names of the functions that recover its panics.
	recoverer string
	// run does the work with a crash at the given point, and returns the
	// pieces that finished.
	run func(app *App, work any, at crash.Point) ([]string, error)
}

// report fails the test.
func (k kind) report(t *testing.T, crash string, repeats []effects.Repeat) {
	t.Helper()
	tips := advice(k.key)
	if k.strict {
		tips = append(tips, effects.Advice{Mark: emailPrefix, Text: "Strict mode counts each email. If the provider honours email IDs, declare app.TrustEmailIDs() in setup."})
	}
	t.Error(effects.Describe(crash, repeats, tips))
}

// check reports the work that a crash repeats, after each piece of it and after
// each response.
func check(t *testing.T, k kind, newClient func(testing.TB, ...laraveltest.Option) *laraveltest.Client, setup func(app *App) any, report crash.Report) {
	t.Helper()

	crash.CheckRuns(t, k.label, k.strict, func(t *testing.T, at crash.Point) (crash.Run, error) {
		t.Helper()
		app, err := boot(t, newClient, k.recoverer)
		if err != nil {
			return crash.Run{}, err
		}
		if k.strict {
			app.strict = true
			app.httpLog.Strict()
		}
		work := setup(app)
		if work == nil {
			return crash.Run{}, errors.New("setup returned nothing to test")
		}
		var done []string
		did, err := effects.During(app.countEffects, func() error {
			done, err = k.run(app, work, at)
			return err
		})
		var state map[string]string
		if err == nil && done != nil {
			app.httpLog.Log(t)
			state, err = app.snapshots.Read()
			if err := app.checks.Verify(); err != nil {
				t.Errorf("onceproof: %v", err)
			}
		}
		if err == nil && done == nil {
			if k.strict {
				return crash.Run{}, errors.New("cannot exercise a retry because the job allows only one try or one error")
			}
			t.Log("onceproof: Laravel doesn't run this job again after a crash, because its options allow only one try or one error")
		}

		return crash.Run{Worker: app.worker, State: state, Did: did, Allowed: app.allowed, Work: done, Unseen: app.unseen}, err
	}, report)
}

// boot creates the application for one run.
func boot(t *testing.T, newClient func(testing.TB, ...laraveltest.Option) *laraveltest.Client, recoverer string) (*App, error) {
	t.Helper()

	app := &App{
		t:        t,
		counts:   map[string]func() int{},
		allowed:  map[string]bool{},
		worker:   crash.NewWorker(recoverer),
		answers:  map[string][]any{},
		answered: map[int]bool{},
	}
	installed := false
	client := newClient(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		if recoverer == queuedJobs.recoverer && options.Logger != nil {
			options.Logger = jobLogger(options.Logger, app.worker)
		}
		customize := options.HTTP
		options.HTTP = func(client *httpclient.Client) *httpclient.Client {
			if customize != nil {
				client = customize(client)
			}
			installed = true

			return client.AfterResponse(app.responded)
		}
	}))
	if !installed {
		return nil, errors.New("crashes after a response would be missed: pass the options that the function for creating test clients receives on to laraveltest.New")
	}
	if ctx := client.Context(); hasDatabase(ctx) && !db.From(ctx).InTransaction() {
		return nil, errors.New("rows from one run would reach the next: pass laraveltest.RefreshDatabase where the test client is created")
	}

	app.Client, app.HTTP, app.Mail = client, httpclienttest.New(client), mailtest.New(client)

	return app, nil
}

// responded tells the worker which request got a response. The response only
// has an address, so the request is the first one sent there without a
// response, or the first one anywhere after a redirect.
func (a *App) responded(response *httpclient.Response) {
	a.mu.Lock()
	found, name := -1, ""
	records := a.HTTP.Recorded()
	// A connection failure and a request allowed through to a test server
	// both have a nil fake response. Prefer a recorded reply. A failed POST
	// must never take a later GET's turn, including after a successful retry.
	target := response.URL.String()
	faked := false
	for _, record := range records {
		if record.Response != nil && record.Request.URL == target {
			faked = true
			break
		}
	}
	for i, record := range records {
		sent := record.Request
		here := sent.URL == target
		if record.Response == nil && (faked || !here) {
			continue
		}
		request := effects.Request{Method: sent.Method, URL: sent.URL}
		if a.answered[i] || !request.Changes() {
			continue
		}
		if found < 0 || here {
			found, name = i, request.Name()
		}
		if here {
			break
		}
	}
	if found >= 0 {
		a.answered[found] = true
	}
	a.mu.Unlock()
	if found >= 0 {
		a.worker.Responded(name)
	}
}

// hasDatabase reports whether the application has a default database.
func hasDatabase(ctx context.Context) bool {
	database := config.From(ctx).Database

	return database.URL != "" || database.Default != ""
}

// advice says how to make each kind of work safe to repeat. key is the code for
// something that stays the same when the work runs again.
func advice(key string) []effects.Advice {
	return []effects.Advice{
		{Mark: effects.RequestMark, Text: "Request: send " + key + " as the Idempotency-Key header."},
		{Mark: emailPrefix, Text: "Email: render it, set its ID to " + key + " and send it with SendEmail. That only helps if your email provider honours the ID, as Resend does. Otherwise accept the repeat with app.Allow."},
		{Mark: rowPrefix, Text: "Row: insert it only if it isn't there yet, with " + key + " in a unique column."},
	}
}

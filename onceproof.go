// Package onceproof tests that a job or message handler is safe to run twice.
//
// A queue that delivers at least once runs a handler again when a worker stops
// before it can confirm the message. Work that isn't protected then happens
// twice, such as charging a card. [Func] makes that happen in a test, and
// fails the test when the second run repeats work.
//
// For Laravel Go workflows, use the module
// github.com/endritv/onceproof/laravelgo.
package onceproof

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/endritv/onceproof/internal/crash"
	"github.com/endritv/onceproof/internal/effects"
)

// Run is what the code under test works with. Every run gets a new one.
type Run struct {
	// Client records requests instead of sending them. Give it to the code
	// under test, or to any SDK that accepts an [http.Client].
	Client *http.Client
	// Responses answers the requests. Patterns can name a method and a host,
	// such as "POST api.stripe.com/v1/charges". A request without a matching
	// pattern gets an empty 200 OK.
	Responses *http.ServeMux

	boundaries boundaries
	snapshots  effects.Snapshots
	checks     effects.Checks
	requests   *recorder
	httpLog    effects.RequestLog
	worker     *crash.Worker
	t, parent  *testing.T
	counts     map[string]func() int
	allowed    map[string]bool
}

// Check registers a read-only assertion in setup. It runs after the normal
// delivery and after each successful replay, before the test cleans up. For
// Concurrent it runs once after both handlers have returned in the paired run.
func (r *Run) Check(name string, check func() error) {
	r.checks.Add(name, check)
}

func (r *Run) checkState() error { return r.checks.Verify() }

// Snapshot reads a stable representation of final state at the end of each
// successful run. Each replay must match the normal run. Only the name is
// reported on mismatch. Omit generated IDs and timestamps from the value.
func (r *Run) Snapshot(name string, read func() (string, error)) {
	r.snapshots.Add(name, read)
}

// Count checks something that Client doesn't see, such as rows in a database.
// count returns how often it has happened so far in this run, and name is what
// the report calls it. Use a name distinct from automatic effects.
// Call Count from the setup goroutine. A blank name, nil callback or
// repeated name fails the current subtest immediately.
//
//	run.Count("text message", func() int { return len(texts.Sent) })
func (r *Run) Count(name string, count func() int) {
	r.t.Helper()
	if strings.TrimSpace(name) == "" {
		r.t.Fatal("onceproof: Count needs a nonblank name")
	}
	if count == nil {
		r.t.Fatalf("onceproof: Count(%q) needs a callback", name)
	}
	if _, exists := r.counts[name]; exists {
		r.t.Fatalf("onceproof: Count(%q) was registered twice", name)
	}
	r.counts[name] = count
}

// CheckKeys fails the test if writes with the same method, target and
// Idempotency-Key have different bodies in one run. It compares bytes, so
// even a change in JSON whitespace counts. Call it in setup.
func (r *Run) CheckKeys() { r.httpLog.CheckKeys() }

// TrustKeys declares that the provider honours Idempotency-Key for the
// entire retry window. Call it in setup with an exact host such as
// "pay.test" or "pay.test:8443". Host matching ignores case and includes
// the port. Use IgnoreKeys instead for providers that ignore the header.
func (r *Run) TrustKeys(host string) { r.httpLog.TrustKeys(host) }

// IgnoreKeys models a provider that ignores Idempotency-Key. Call it in
// setup with a URL host such as "pay.test" or "pay.test:8443". The host
// must match exactly including any port, ignoring case. CheckKeys skips
// this host. Identical PUT and DELETE requests still count once.
func (r *Run) IgnoreKeys(host string) { r.httpLog.IgnoreKeys(host) }

// Allow accepts that a crash repeats effect, because that's known to be safe.
// Copy effect from the report, without its counts:
//
//	run.Allow("POST https://hooks.slack.com/services")
func (r *Run) Allow(effect string) {
	r.allowed[effect] = true
}

// Func fails the test when running a function again repeats work.
//
// It runs the function once normally. Then it starts over and runs it twice,
// as a queue does when a worker stops before it can confirm the message. It
// does the same with a crash right after each response, before the function
// can act on it, and at each [Run.Boundary] observed in the normal run.
// Each time it compares what happened: the requests sent with
// [Run.Client], except those that only read, and anything added with
// [Run.Count].
//
// A crash is a panic, so that database transactions roll back. Func can't
// crash after a request that the function sends from a goroutine of its own,
// and skips that part of the test.
//
// setup prepares each run and returns the function to test. Create everything
// that the function changes in setup, so that nothing is left from the run
// before:
//
//	func TestOrderPaidIsSafeToRepeat(t *testing.T) {
//		onceproof.Func(t, func(t *testing.T, run *onceproof.Run) func(context.Context) error {
//			run.Responses.HandleFunc("POST api.stripe.com/v1/charges", chargeOK)
//			billing := payments.New(run.Client)
//
//			return func(ctx context.Context) error { return HandleOrderPaid(ctx, billing, message) }
//		})
//	}
func Func(t *testing.T, setup func(t *testing.T, run *Run) func(context.Context) error) {
	t.Helper()

	checkFunc(t, setup, false, report)
}

// StrictFunc adds missing-effect, skipped-replay and provider checks to [Func].
// Declare [Run.TrustKeys] or [Run.IgnoreKeys] for providers whose keys recur.
// Trusted retries must send byte-identical request bodies.
func StrictFunc(t *testing.T, setup func(t *testing.T, run *Run) func(context.Context) error) {
	t.Helper()
	checkFunc(t, setup, true, report)
}

func report(t *testing.T, crash string, repeats []effects.Repeat) {
	t.Helper()
	t.Error(effects.Describe(crash, repeats, advice))
}

// advice says how to make each kind of work in a function safe to repeat.
var advice = []effects.Advice{
	{Mark: effects.RequestMark, Text: "Request: send an Idempotency-Key header that is the same each time the message is delivered, such as the message's ID."},
}

// checkFunc reports the work that running the function again repeats, after it
// finished, at named boundaries and after each response.
func checkFunc(parent *testing.T, setup func(t *testing.T, run *Run) func(context.Context) error, strict bool, report crash.Report) {
	parent.Helper()

	var baseline boundaries
	crash.CheckRuns(parent, "%s", strict, func(t *testing.T, at crash.Point) (crash.Run, error) {
		t.Helper()
		run, function := prepareMode(t, parent, setup, strict)
		run.worker.Start(at.Turns)
		did, err := effects.During(run.countEffects, func() error { return run.deliver(t.Context(), function, at) })
		if err == nil {
			err = run.boundaries.verify(at, baseline, strict)
		}
		if at == (crash.Point{}) {
			baseline = run.boundaries
		}
		var state map[string]string
		if err == nil {
			state, err = run.snapshots.Read()
			if strict && len(run.boundaries.hits) > 0 && !run.observesOutcome(did, state) {
				t.Error("onceproof: Boundary alone observes no effects. Add Count, Check or Snapshot for the outcome")
			}
			run.httpLog.Log(t)
			if err := run.checkState(); err != nil {
				t.Errorf("onceproof: %v", err)
			}
		}

		return crash.Run{
			Worker: run.worker, State: state, Did: did, Allowed: run.allowed,
			Work: append([]string{functionWork}, run.boundaries.order...),
		}, err
	}, report)
}

// deliver runs the function, and runs it again if there is a crash.
func (r *Run) deliver(ctx context.Context, function func(context.Context) error, at crash.Point) error {
	r.boundaries.target = at.After
	panicked, err := untilCrash(ctx, r.worker, function)
	state := r.worker.State()
	switch {
	case state.Crashed && !panicked:
		if at.After != "" {
			return fmt.Errorf("the code under test recovered from the simulated crash after %s", at.After)
		}
		return state.Recovered()
	case err != nil:
		return fmt.Errorf("the function fails without a crash, so there is nothing to compare: %w", err)
	case !state.Crashed && at.After == "":
		return nil
	case !state.Crashed && at.After != functionWork:
		return fmt.Errorf("did not reach %s on the first delivery", at.After)
	}
	r.boundaries.retry = true
	if err := function(ctx); err != nil {
		return fmt.Errorf("the function succeeds normally, but fails when it runs again after a crash: %w", err)
	}

	return nil
}

// untilCrash runs the function and recovers a simulated crash, but no other
// panic. [crash.Worker] looks for its name on the stack.
func untilCrash(ctx context.Context, worker *crash.Worker, function func(context.Context) error) (panicked bool, err error) {
	defer func() {
		if worker.State().Crashed {
			// A failing defer can replace the simulated crash with a real panic.
			p := recover()
			if p != nil && p != crash.Err {
				panic(p)
			}
			panicked = p != nil
		}
	}()

	return false, function(ctx)
}

// prepare creates a run and the function to test in it.
func prepare(t *testing.T, setup func(t *testing.T, run *Run) func(context.Context) error) (*Run, func(context.Context) error) {
	t.Helper()

	return prepareMode(t, t, setup, false)
}

func prepareMode(t, parent *testing.T, setup func(t *testing.T, run *Run) func(context.Context) error, strict bool) (*Run, func(context.Context) error) {
	t.Helper()
	responses, worker := http.NewServeMux(), crash.NewWorker("github.com/endritv/onceproof.untilCrash")
	requests := &recorder{responses: responses, worker: worker}
	run := &Run{
		Client:    &http.Client{Transport: requests},
		Responses: responses,
		requests:  requests,
		worker:    worker,
		t:         t,
		parent:    parent,
		counts:    map[string]func() int{},
		allowed:   map[string]bool{},
	}
	if strict {
		run.httpLog.Strict()
	}
	function := setup(t, run)
	if function == nil {
		t.Fatal("onceproof: setup returned no function to test")
	}

	// A write that seeds a fixture must not consume a simulated timeout.
	requests.mu.Lock()
	requests.active = true
	requests.mu.Unlock()

	return run, function
}

// countEffects returns how often each effect has happened so far.
func (r *Run) countEffects() (map[string]int, error) {
	counts, err := r.httpLog.Count(r.requests.all())
	if err != nil {
		return nil, err
	}

	return counts, effects.AddCounts(counts, r.counts)
}

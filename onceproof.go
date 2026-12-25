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
	"net/http"
	"testing"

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

	requests *recorder
	counts   map[string]func() int
	allowed  map[string]bool
}

// Count checks something that Client doesn't see, such as rows in a database.
// count returns how often it has happened so far in this run, and name is what
// the report calls it:
//
//	run.Count("text message", func() int { return len(texts.Sent) })
func (r *Run) Count(name string, count func() int) {
	r.counts[name] = count
}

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
// as a queue does when a worker stops before it can confirm the message, and
// compares what happened: the requests sent with [Run.Client], except those
// that only read, and anything added with [Run.Count].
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

	checkFunc(t, setup, func(t *testing.T, repeats []effects.Repeat) {
		t.Helper()
		t.Error(effects.Describe("the function", repeats, advice))
	})
}

// advice says how to make each kind of work in a function safe to repeat.
var advice = []effects.Advice{
	{Mark: effects.RequestMark, Text: "Request: send an Idempotency-Key header that is the same each time the message is delivered, such as the message's ID."},
}

// checkFunc compares one run of the function with two in a row, and reports
// the work that the second one repeated.
func checkFunc(t *testing.T, setup func(t *testing.T, run *Run) func(context.Context) error, report func(t *testing.T, repeats []effects.Repeat)) {
	t.Helper()

	var normal map[string]int
	if !t.Run("normal run", func(t *testing.T) {
		t.Helper()
		run, function := prepare(t, setup)
		did, err := effects.During(run.countEffects, func() error { return function(t.Context()) })
		if err != nil {
			t.Fatalf("onceproof: the function fails without a crash, so there is nothing to compare: %v", err)
		}
		normal = did
	}) {
		return
	}
	t.Run("crash after the function", func(t *testing.T) {
		t.Helper()
		run, function := prepare(t, setup)
		crashed, err := effects.During(run.countEffects, func() error {
			if err := function(t.Context()); err != nil {
				return err
			}
			return function(t.Context())
		})
		if err != nil {
			t.Fatalf("onceproof: the function succeeds once, but fails when it runs again: %v", err)
		}
		if repeats := effects.Compare(normal, crashed, run.allowed); len(repeats) > 0 {
			report(t, repeats)
		}
	})
}

// prepare creates a run and the function to test in it.
func prepare(t *testing.T, setup func(t *testing.T, run *Run) func(context.Context) error) (*Run, func(context.Context) error) {
	t.Helper()

	responses := http.NewServeMux()
	requests := &recorder{responses: responses}
	run := &Run{
		Client:    &http.Client{Transport: requests},
		Responses: responses,
		requests:  requests,
		counts:    map[string]func() int{},
		allowed:   map[string]bool{},
	}
	function := setup(t, run)
	if function == nil {
		t.Fatal("onceproof: setup returned no function to test")
	}

	return run, function
}

// countEffects returns how often each effect has happened so far.
func (r *Run) countEffects() (map[string]int, error) {
	counts := effects.CountRequests(r.requests.all())
	for name, count := range r.counts {
		counts[name] = count()
	}

	return counts, nil
}

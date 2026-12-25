// Package onceproof tests that Laravel Go workflows survive a crash.
//
// A worker can stop after a step has done its work but before Laravel saves
// the step's result. Laravel then runs the step again, and work that isn't
// protected happens twice, such as charging a card. [Workflow] makes that
// happen in a test, once after each step, and fails the test when a crash
// repeats work.
package onceproof

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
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
}

// Workflow fails the test when a crash makes a workflow repeat work.
//
// It runs the workflow once normally. Then it runs it again for each step,
// crashing after that step's work and before Laravel saves the result, and
// compares what the two runs did.
//
// Pass the application's own function for creating test clients as newClient,
// such as the starter application's tests.New. It must use
// [laraveltest.RefreshDatabase] if the application has a database. setup
// prepares each run and returns the workflow to start:
//
//	func TestCheckoutSurvivesACrash(t *testing.T) {
//		onceproof.Workflow(t, tests.New, func(app *onceproof.App) any {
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

	checkWorkflow(t, newClient, setup, func(t *testing.T, crash string, repeats []repeat) {
		t.Helper()
		t.Error(describe(crash, repeats))
	})
}

// boot creates the application for one run.
func boot(t *testing.T, newClient func(testing.TB, ...laraveltest.Option) *laraveltest.Client) (*App, error) {
	t.Helper()

	client := newClient(t)
	ctx := client.Context()
	database := config.From(ctx).Database
	if (database.URL != "" || database.Default != "") && !db.From(ctx).InTransaction() {
		return nil, errors.New("rows from one run would reach the next: pass laraveltest.RefreshDatabase where the test client is created")
	}

	return &App{Client: client, HTTP: httpclienttest.New(client)}, nil
}

// describe formats the work that a crash repeated.
func describe(crash string, repeats []repeat) string {
	var b strings.Builder
	fmt.Fprintf(&b, "onceproof: a crash after %s repeats work", crash)
	for _, r := range repeats {
		fmt.Fprintf(&b, "\n  %s   expected %d, got %d", r.effect, r.want, r.got)
	}
	b.WriteString("\n  Send workflow.CurrentStep(ctx).Key as the Idempotency-Key header.")

	return b.String()
}

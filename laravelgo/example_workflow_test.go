package laravelgo_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/endritv/onceproof/laravelgo"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/workflow"
)

type Checkout struct{ Order string }

func (c Checkout) receipt() mail.Message {
	return mail.Message{Subject: "Receipt for order " + c.Order, Text: "Paid in full."}
}

func (c Checkout) Handle(run *workflow.Run) error {
	return run.Do("receipt", func(ctx context.Context) error {
		to := mail.To(mail.Address{Email: "buyer@example.test"})
		email, err := to.Render(ctx, c.receipt())
		if err != nil {
			return err
		}
		// Retrying this step must reuse the ID of the first attempt.
		email.ID = workflow.CurrentStep(ctx).Key
		return to.SendEmail(ctx, email)
	})
}

func checkWorkflow(t *testing.T) {
	newClient := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		opts := laravel.Options{
			Workflows:  []any{Checkout{}},
			Drivers:    []db.Driver{sqlite.Driver},
			Migrations: []db.Migration{{Name: "workflow_tables", Run: workflow.CreateTables}},
		}
		env := laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"})
		return laraveltest.New(t, opts, append(with, laraveltest.RefreshDatabase, env)...)
	}

	laravelgo.Workflow(t, newClient, func(app *laravelgo.App) any {
		app.TrustEmailIDs()
		app.Check("receipt", func() error {
			emails := app.Mail.Emails()
			if len(emails) == 0 || !emails[0].HasTo("buyer@example.test") {
				return errors.New("missing buyer receipt")
			}
			return nil
		})
		return Checkout{Order: "42"}
	})
}

// Preview the receipt. Call checkWorkflow(t) from a Go test for a replay
// using in-memory SQLite and fake mail. The example assumes that the mail
// provider deduplicates email IDs across retries.
func ExampleWorkflow() {
	checkout := Checkout{Order: "42"}
	fmt.Println(checkout.receipt().Subject)
	// Output: Receipt for order 42
}

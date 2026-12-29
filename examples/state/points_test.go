package state

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/endritv/onceproof/examples/shop"
	"github.com/endritv/onceproof/laravelgo"
	"go.laravel.com/db"
	"go.laravel.com/workflow"
)

type reward struct {
	InvoiceID, Cents int
	Increment        bool
}

func (r reward) Handle(run *workflow.Run) error {
	return run.Do("reward", func(ctx context.Context) error {
		// Each invoice owns its points, so replay can safely set the same value.
		query := "update invoices set points = ? where id = ?"
		if r.Increment {
			query = "update invoices set points = points + ? where id = ?"
		}
		_, err := db.Exec(ctx, query, r.Cents/100, r.InvoiceID)
		return err
	})
}

func TestInvoicePoints(t *testing.T) {
	laravelgo.StrictWorkflow(t, shop.NewClient(reward{}), func(app *laravelgo.App) any {
		ctx := app.Context()
		if _, err := db.Exec(ctx, "create table invoices (id integer primary key, points integer not null)"); err != nil {
			t.Error(err)
			return nil
		}
		if _, err := db.Exec(ctx, "insert into invoices values (42, 0)"); err != nil {
			t.Error(err)
			return nil
		}
		app.Check("invoice 42", func() error {
			points, err := db.SelectOne[int](ctx, "select points from invoices where id = 42")
			if err != nil {
				return err
			}
			if points != 49 {
				return fmt.Errorf("got %d reward points, want 49", points)
			}
			return nil
		})

		return reward{InvoiceID: 42, Cents: 4900, Increment: os.Getenv("ONCEPROOF_STATE_UNSAFE") == "1"}
	})
}

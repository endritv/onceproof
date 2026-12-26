// Package shop holds what both checkouts share: an orders table, a payment
// provider, a receipt and the application itself.
package shop

import (
	"context"
	"fmt"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/schema"
	"go.laravel.com/workflow"
)

// ChargesURL is where the payment provider takes charges.
const ChargesURL = "https://api.pay.test/v1/charges"

// Order is a row of the orders table.
type Order struct {
	ID    int64  `db:"id"`
	Email string `db:"email"`
	Cents int64  `db:"cents"`
	Paid  bool   `db:"paid"`
}

// CreateOrder adds an unpaid order.
func CreateOrder(ctx context.Context) (Order, error) {
	order := Order{Email: "ada@example.test", Cents: 4900}
	id, err := db.Table("orders").InsertGetID(ctx, db.Values{"email": order.Email, "cents": order.Cents, "paid": false})
	order.ID = id

	return order, err
}

// FindOrder returns the order with the given ID.
func FindOrder(ctx context.Context, id int64) (Order, error) {
	return db.SelectOne[Order](ctx, "select id, email, cents, paid from orders where id = ?", id)
}

// MarkPaid saves that the order was charged.
func MarkPaid(ctx context.Context, id int64) error {
	_, err := db.Exec(ctx, "update orders set paid = ? where id = ?", true, id)
	return err
}

// Receipt is the email that a customer gets after paying.
type Receipt struct{ Order Order }

// Build writes the email.
func (r Receipt) Build(context.Context) mail.Message {
	return mail.Message{Subject: "Your receipt", Text: fmt.Sprintf("Thanks! You paid $%d.%02d.", r.Order.Cents/100, r.Order.Cents%100)}
}

// NewClient returns a function that creates test clients for an application
// with the given workflow, like the starter application's tests.New.
func NewClient(checkout any) func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	return func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		return laraveltest.New(t, laravel.Options{
			Drivers:   []db.Driver{sqlite.Driver},
			Workflows: []any{checkout},
			Migrations: []db.Migration{
				{Name: "create_workflow_tables", Run: workflow.CreateTables},
				{Name: "create_orders_table", Run: func(ctx context.Context) error {
					return schema.Create(ctx, "orders", func(table *schema.Blueprint) {
						table.ID()
						table.String("email")
						table.BigInteger("cents")
						table.Boolean("paid")
					})
				}},
			},
		}, append(with, laraveltest.RefreshDatabase, laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}))...)
	}
}

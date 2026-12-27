// Package state checks that retrying leaves the order and its receipt intact.
package state

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"

	"github.com/endritv/onceproof"
	"github.com/endritv/onceproof/examples/fixed"
	"github.com/endritv/onceproof/examples/handler"
	"github.com/endritv/onceproof/examples/shop"
	"github.com/endritv/onceproof/laravelgo"
)

// The application depends on this small part of its SDK. Inject the same
// interface into a gRPC client wrapper to keep the test independent of gRPC.
type receipts interface {
	Send(context.Context, string) error
}

type fakeReceipts struct{ orders []string }

func (f *fakeReceipts) Send(_ context.Context, order string) error {
	f.orders = append(f.orders, order)
	return nil
}

func TestCheckout(t *testing.T) {
	onceproof.StrictFunc(t, func(_ *testing.T, run *onceproof.Run) func(context.Context) error {
		run.TrustKeys("api.pay.test")
		sender := &fakeReceipts{}
		run.Count("SDK receipt", func() int { return len(sender.orders) })
		run.Check("recipient", func() error {
			if len(sender.orders) != 1 || sender.orders[0] != "order-1" {
				return errors.New("expected one receipt for order-1")
			}
			return nil
		})
		status := "new"
		run.Snapshot("order", func() (string, error) { return status, nil })
		return func(ctx context.Context) error {
			return checkout(ctx, run.Client, sender, &status)
		}
	})
}

func checkout(ctx context.Context, client *http.Client, sender receipts, status *string) error {
	if *status == "paid" {
		return nil
	}
	// A retry must resume a started order. Returning early for
	// "started" would leave the charge without a receipt.
	*status = "started"
	message := handler.Message{ID: "payment-1", Order: "order-1"}
	if err := handler.Charge(ctx, client, message); err != nil {
		return err
	}
	if err := sender.Send(ctx, message.Order); err != nil {
		return err
	}
	*status = "paid"
	return nil
}

func TestPersistedCheckout(t *testing.T) {
	laravelgo.StrictWorkflow(t, shop.NewClient(fixed.Checkout{}), func(app *laravelgo.App) any {
		app.TrustKeys("api.pay.test")
		app.TrustEmailIDs()
		order, err := shop.CreateOrder(app.Context())
		if err != nil {
			t.Error(err)
			return nil
		}
		app.Snapshot("order paid", func() (string, error) {
			current, err := shop.FindOrder(app.Context(), order.ID)
			return strconv.FormatBool(current.Paid), err
		})
		return fixed.Checkout{OrderID: order.ID}
	})
}

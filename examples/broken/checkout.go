// Package broken is a checkout that looks safe to run again, but isn't. Its
// test fails on purpose.
package broken

import (
	"context"

	"github.com/endritv/onceproof/examples/shop"
	"go.laravel.com/httpclient"
	"go.laravel.com/mail"
	"go.laravel.com/workflow"
)

// Checkout charges an order and sends the receipt.
type Checkout struct {
	OrderID int64 `json:"order_id"`
}

// Handle runs the checkout.
func (c Checkout) Handle(run *workflow.Run) error {
	if err := run.Do("charge card", c.charge); err != nil {
		return err
	}

	return run.Do("send receipt", c.sendReceipt)
}

// charge skips orders that are paid already. A worker that dies after the
// charge, but before MarkPaid, still charges the customer twice.
func (c Checkout) charge(ctx context.Context) error {
	order, err := shop.FindOrder(ctx, c.OrderID)
	if err != nil || order.Paid {
		return err
	}
	if _, err := httpclient.JSON(map[string]int64{"amount": order.Cents}).Post(ctx, shop.ChargesURL); err != nil {
		return err
	}

	return shop.MarkPaid(ctx, order.ID)
}

// sendReceipt sends a second receipt if the worker dies before Laravel saves
// that the step is done.
func (c Checkout) sendReceipt(ctx context.Context) error {
	order, err := shop.FindOrder(ctx, c.OrderID)
	if err != nil {
		return err
	}

	return mail.To(mail.Address{Email: order.Email}).Send(ctx, shop.Receipt{Order: order})
}

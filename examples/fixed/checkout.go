// Package fixed is the checkout from package broken, made safe to run again.
package fixed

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

// The step key survives retries. This example assumes the provider
// returns the original charge when it sees that key again.
func (c Checkout) charge(ctx context.Context) error {
	order, err := shop.FindOrder(ctx, c.OrderID)
	if err != nil || order.Paid {
		return err
	}
	request := httpclient.JSON(map[string]int64{"amount": order.Cents}).
		Header("Idempotency-Key", workflow.CurrentStep(ctx).Key)
	if _, err := request.Post(ctx, shop.ChargesURL); err != nil {
		return err
	}

	return shop.MarkPaid(ctx, order.ID)
}

// Reusing the step key only prevents a second receipt if the mail
// provider deduplicates by message ID across retries.
func (c Checkout) sendReceipt(ctx context.Context) error {
	order, err := shop.FindOrder(ctx, c.OrderID)
	if err != nil {
		return err
	}
	to := mail.To(mail.Address{Email: order.Email})
	email, err := to.Render(ctx, shop.Receipt{Order: order})
	if err != nil {
		return err
	}
	email.ID = workflow.CurrentStep(ctx).Key

	return to.SendEmail(ctx, email)
}

// Package job charges an order in a retryable Laravel Go job.
package job

import (
	"context"

	"go.laravel.com/httpclient"
	"go.laravel.com/queue"
)

// Charge asks the payment provider to collect Cents for an order.
type Charge struct {
	OrderID string
	Cents   int64
}

// JobOptions lets Laravel retry the job if the worker stops.
func (Charge) JobOptions() queue.Options { return queue.Options{Tries: 3} }

// Handle sends the same key on every attempt of this job. Remove the header
// to see the test catch a second charge.
func (j Charge) Handle(ctx context.Context) error {
	request := httpclient.JSON(map[string]any{"order": j.OrderID, "amount": j.Cents}).
		Header("Idempotency-Key", string(queue.AttemptOf(ctx).ID()))
	_, err := request.Post(ctx, "https://api.pay.test/v1/charges")

	return err
}

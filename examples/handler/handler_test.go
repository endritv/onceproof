package handler

import (
	"context"
	"testing"

	"github.com/endritv/onceproof"
)

func TestChargeSurvivesACrash(t *testing.T) {
	onceproof.Func(t, func(t *testing.T, run *onceproof.Run) func(context.Context) error {
		message := Message{ID: "msg_1", Order: "order_1"}

		return func(ctx context.Context) error {
			return Charge(ctx, run.Client, message)
		}
	})
}

// Package overlap tests simultaneous deliveries with a fake receipt sender.
package overlap

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/endritv/onceproof"
)

func TestSendReceipt(t *testing.T) {
	onceproof.Concurrent(t, func(_ *testing.T, run *onceproof.Run) func(context.Context) error {
		var claimed atomic.Bool
		var sent atomic.Int32
		run.Count("receipt", func() int { return int(sent.Load()) })
		return func(ctx context.Context) error {
			// Both workers see an unclaimed receipt before either can claim it.
			if claimed.Load() {
				return nil
			}
			if err := onceproof.Rendezvous(ctx); err != nil {
				return err
			}
			// Only the winner sends. Replacing this block with an unconditional
			// Store and Add demonstrates the duplicate, even on one CPU.
			if claimed.CompareAndSwap(false, true) {
				sent.Add(1)
			}
			return nil
		}
	})
}

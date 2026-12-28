package onceproof_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/endritv/onceproof"
)

type mailbox struct {
	claimed atomic.Bool
	sent    atomic.Int32
}

func (m *mailbox) send() {
	if m.claimed.CompareAndSwap(false, true) {
		m.sent.Add(1)
	}
}

func checkReceipt(t *testing.T) {
	onceproof.Concurrent(t, func(_ *testing.T, run *onceproof.Run) func(context.Context) error {
		var box mailbox
		run.Count("receipt", func() int { return int(box.sent.Load()) })
		return func(ctx context.Context) error {
			// Bring both deliveries to the claim. The baseline proceeds alone.
			if err := onceproof.Rendezvous(ctx); err != nil {
				return err
			}
			box.send()
			return nil
		}
	})
}

// These two workers share one in-memory claim. Call checkReceipt(t) from a
// Go test to compare their sends with a single delivery. A claim shared
// across processes needs durable storage with an atomic operation.
func ExampleConcurrent() {
	var box mailbox
	var workers sync.WaitGroup
	workers.Go(box.send)
	workers.Go(box.send)
	workers.Wait()

	fmt.Println("receipts sent:", box.sent.Load())
	// Output: receipts sent: 1
}

package onceproof

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// This check-then-act bug has no data race and often passes when the
// scheduler lets the first worker finish before the second one reads.
func TestRendezvousDoubleReceipt(t *testing.T) {
	if os.Getenv("ONCEPROOF_DOUBLE_RECEIPT") == "1" {
		Concurrent(t, func(_ *testing.T, run *Run) func(context.Context) error {
			var sent atomic.Bool
			var receipts atomic.Int32
			run.Count("receipt", func() int { return int(receipts.Load()) })
			return func(ctx context.Context) error {
				alreadySent := sent.Load()
				if err := Rendezvous(ctx); err != nil {
					return err
				}
				if !alreadySent {
					sent.Store(true)
					receipts.Add(1)
				}
				return nil
			}
		})
		return
	}

	t.Setenv("GOMAXPROCS", "1")
	out, err := runProbe(t, "^TestRendezvousDoubleReceipt$", "ONCEPROOF_DOUBLE_RECEIPT=1", "-test.timeout=10s")
	if err == nil || !strings.Contains(out, "receipt   expected 1, got 2") ||
		!strings.Contains(out, "--- PASS: TestRendezvousDoubleReceipt/normal_run") {
		t.Fatalf("expected a duplicate only on concurrent delivery, got %v\n%s", err, out)
	}
}

func TestRendezvousRounds(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var arrivals [3]atomic.Int32
	err := deliverTogether(ctx, func(ctx context.Context) error {
		for i := range arrivals {
			arrivals[i].Add(1)
			if err := Rendezvous(ctx); err != nil {
				return err
			}
			if arrivals[i].Load() != 2 {
				return errors.New("a delivery continued alone")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRendezvousPeerLeft(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var first atomic.Bool
	err := deliverTogether(ctx, func(ctx context.Context) error {
		if err := Rendezvous(ctx); err != nil {
			return err
		}
		if first.CompareAndSwap(false, true) {
			return nil
		}
		return Rendezvous(ctx)
	})
	if err == nil || !strings.Contains(err.Error(), "the other delivery finished") {
		t.Fatalf("expected an unmatched call, got %v", err)
	}
}

func TestRendezvousCanceled(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var first atomic.Bool
	err := deliverTogether(ctx, func(ctx context.Context) error {
		if first.CompareAndSwap(false, true) {
			child, stop := context.WithCancel(ctx)
			stop()
			return Rendezvous(child)
		}
		return Rendezvous(ctx)
	})
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "the other delivery finished") {
		t.Fatalf("expected cancellation and an unmatched call, got %v", err)
	}
}

func TestRendezvousCanceledWhileWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		workers := newPair()
		waiter := context.WithValue(ctx, rendezvousKey{}, workers[0])
		result := make(chan error, 1)
		go func() { result <- Rendezvous(waiter) }()

		// Let the first delivery block before cancelling, with its peer still alive.
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatalf("delivery returned before cancellation: %v", err)
		default:
		}
		cancel()

		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Errorf("waiting delivery got %v, want context.Canceled", err)
		}
	})
}

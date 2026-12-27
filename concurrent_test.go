package onceproof

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrent(t *testing.T) {
	phase := 0
	Concurrent(t, func(t *testing.T, run *Run) func(context.Context) error {
		phase++
		var paid atomic.Bool
		var receipts, attempts atomic.Int32
		run.Count("receipt", func() int { return int(receipts.Load()) })
		run.Count("audit entry", func() int { return int(attempts.Load()) })
		run.Allow("audit entry")
		// Force both workers into the handler before either can finish.
		arrived := make(chan struct{})
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		t.Cleanup(cancel)
		return func(delivery context.Context) error {
			if int(attempts.Add(1)) == phase {
				close(arrived)
			}
			select {
			case <-arrived:
			case <-ctx.Done():
				return errors.New("the handlers never overlapped")
			}
			if paid.CompareAndSwap(false, true) {
				receipts.Add(1)
			}
			_, err := post(delivery, run.Client, charges, "order-1")
			return err
		}
	})
}

func TestConcurrentFailures(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_CONCURRENT_CASE"); mode != "" {
		Concurrent(t, func(_ *testing.T, run *Run) func(context.Context) error {
			var calls atomic.Int32
			run.Count("receipt", func() int { return int(calls.Load()) })
			run.Check("balance", func() error {
				if calls.Load() > 1 {
					return errors.New("double debit")
				}
				return nil
			})
			return func(ctx context.Context) error {
				if calls.Add(1) == 2 && mode == "error" {
					return errors.New("duplicate order")
				}
				_, err := post(ctx, run.Client, charges, "")
				return err
			}
		})
		return
	}
	for mode, want := range map[string][]string{
		"unsafe": {"concurrent deliveries repeat work", "POST https://pay.test/charges   expected 1, got 2", "receipt   expected 1, got 2", `Check("balance"): double debit`},
		"error":  {"onceproof: duplicate order"},
	} {
		t.Run(mode, func(t *testing.T) {
			out, err := runProbe(t, "^TestConcurrentFailures$", "ONCEPROOF_CONCURRENT_CASE="+mode)
			if err == nil || !strings.Contains(out, "--- FAIL: TestConcurrentFailures/concurrent_deliveries") {
				t.Fatalf("expected concurrent deliveries to fail, got %v\n%s", err, out)
			}
			for _, line := range want {
				if !strings.Contains(out, line) {
					t.Errorf("missing %q in output\n%s", line, out)
				}
			}
		})
	}
}

// A skipped or unreadable baseline must never start the pair. Otherwise
// even a correct handler would appear to have added two effects.
func TestConcurrentNeedsBaseline(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_BASELINE"); mode != "" {
		check := StrictConcurrent
		if mode == "optional" {
			check = Concurrent
		}
		check(t, func(t *testing.T, run *Run) func(context.Context) error {
			if mode != "unreadable" {
				t.Skip("fixture unavailable")
			}
			run.Snapshot("ledger", func() (string, error) {
				return "", errors.New("read transaction aborted")
			})
			return func(context.Context) error { return nil }
		})
		return
	}

	for _, tc := range []struct {
		mode, outcome, diagnostic string
	}{
		{"optional", "SKIP", "the normal run was skipped or filtered out"},
		{"required", "FAIL", "the normal run was skipped or filtered out"},
		{"unreadable", "FAIL", `reading Snapshot("ledger"): read transaction aborted`},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			out, err := runProbe(t, "^TestConcurrentNeedsBaseline$", "ONCEPROOF_BASELINE="+tc.mode)

			if (err != nil) != (tc.outcome == "FAIL") || !strings.Contains(out, "--- "+tc.outcome+": TestConcurrentNeedsBaseline (") ||
				!strings.Contains(out, tc.diagnostic) || strings.Contains(out, "/concurrent_deliveries") || strings.Contains(out, "panic:") {
				t.Fatalf("expected %s before the pair, got %v\n%s", tc.outcome, err, out)
			}
		})
	}
}

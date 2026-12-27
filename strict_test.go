package onceproof

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

func TestStrictDeliveries(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_STRICT"); mode != "" {
		check := StrictFunc
		if strings.HasPrefix(mode, "pair") {
			check = StrictConcurrent
		}
		if mode == "legacy" {
			check = Func
		}
		check(t, func(t *testing.T, r *Run) func(context.Context) error {
			if mode != "unknown" && mode != "legacy" {
				r.TrustKeys("pay.test")
			}
			var receipts, balance atomic.Int32
			balance.Store(100)
			r.Count("SDK receipt", func() int { return int(receipts.Load()) })
			r.Allow("SDK receipt")
			r.Snapshot("balance", func() (string, error) { return fmt.Sprintf("private-balance-%d", balance.Load()), nil })
			started := false
			return func(ctx context.Context) error {
				if mode == "lost" || mode == "pair drift" {
					balance.Add(-10)
				}
				if mode == "lost" {
					if started {
						return nil
					}
					started = true
				}
				charge := func() error { _, err := post(ctx, r.Client, charges, "order1"); return err }
				if mode == "async" {
					done := make(chan error)
					go func() { done <- charge() }()
					return <-done
				}
				if err := charge(); err != nil {
					return err
				}
				receipts.Add(1)
				return nil
			}
		})
		return
	}
	for _, tc := range []struct {
		name, mode, filter string
		pass               bool
		want               []string
	}{
		{"explicit", "safe", "", true, []string{"crash_after_response_1"}},
		{"unknown", "unknown", "", false, []string{"declare TrustKeys"}},
		{"compatibility", "legacy", "", true, []string{"assuming the provider"}},
		{"missing and drift", "lost", "", false, []string{"SDK receipt   expected 1, got 0", `Snapshot("balance") differs`}},
		{"async response", "async", "", false, []string{"can't crash after the response"}},
		{"baseline excluded", "safe", "/^crash_after_response_1$", false, []string{"skipped or filtered out"}},
		{"response excluded", "safe", "/^(normal_run|crash_after_the_function)$", false, []string{"skipped or filtered out"}},
		{"concurrent", "pair", "", true, []string{"concurrent_deliveries"}},
		{"concurrent drift", "pair drift", "", false, []string{`Snapshot("balance") differs`}},
		{"concurrent excluded", "pair", "/^normal_run$", false, []string{"concurrent deliveries were skipped"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^TestStrictDeliveries$"+tc.filter)
			cmd.Env = append(os.Environ(), "ONCEPROOF_STRICT="+tc.mode)
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.pass || strings.Contains(string(out), "private-balance") || strings.Contains(string(out), "panic:") {
				t.Fatalf("unexpected result %v\n%s", err, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(string(out), want) {
					t.Fatalf("missing %q\n%s", want, out)
				}
			}
		})
	}
}

// One read per completed run, including a pair of deliveries that share state.
// The same setup must work in both strict entry points.
func TestStrictStableSnapshot(t *testing.T) {
	reads := 0
	setup := func(_ *testing.T, run *Run) func(context.Context) error {
		run.TrustKeys("pay.test")
		var paid atomic.Bool
		run.Snapshot("order", func() (string, error) {
			reads++
			if !paid.Load() {
				return "", errors.New("read the order before the payment completed")
			}
			return "paid", nil
		})
		return func(ctx context.Context) error {
			if err := Rendezvous(ctx); err != nil {
				return err
			}
			if _, err := post(ctx, run.Client, charges, "order-1"); err != nil {
				return err
			}
			paid.Store(true)
			return nil
		}
	}
	t.Run("serial", func(t *testing.T) { StrictFunc(t, setup) })
	t.Run("pair", func(t *testing.T) { StrictConcurrent(t, setup) })
	if reads != 5 {
		t.Errorf("read the order %d times, want 3 serial and 2 concurrent runs", reads)
	}
}

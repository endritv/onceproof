package onceproof

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// An order marked started can lose its confirmation if the worker dies
// between the provider accepting the payment and the local update.
func TestCheckIncompleteOrder(t *testing.T) {
	if os.Getenv("ONCEPROOF_PARTIAL") == "1" {
		Func(t, func(_ *testing.T, run *Run) func(context.Context) error {
			started, confirmed := false, false
			run.Check("confirmation", func() error {
				if !confirmed {
					return errors.New("order still pending")
				}
				return nil
			})
			return func(ctx context.Context) error {
				if started {
					return nil
				}
				started = true
				_, err := post(ctx, run.Client, charges, "order-1")
				confirmed = err == nil
				return err
			}
		})
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestCheckIncompleteOrder$", "-test.v")
	cmd.Env = append(os.Environ(), "ONCEPROOF_PARTIAL=1")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), `Check("confirmation"): order still pending`) ||
		!strings.Contains(string(out), "--- FAIL: TestCheckIncompleteOrder/crash_after_response_1") ||
		!strings.Contains(string(out), "--- PASS: TestCheckIncompleteOrder/crash_after_the_function") {
		t.Fatalf("unexpected result %v\n%s", err, out)
	}
}

func TestCheckConfirmedOrder(t *testing.T) {
	checked := 0
	Func(t, func(_ *testing.T, run *Run) func(context.Context) error {
		confirmed := false
		run.Check("confirmation", func() error {
			checked++
			if !confirmed {
				return errors.New("order still pending")
			}
			return nil
		})
		return func(ctx context.Context) error {
			if confirmed {
				return nil
			}
			_, err := post(ctx, run.Client, charges, "order-1")
			confirmed = err == nil
			return err
		}
	})
	if checked != 3 {
		t.Errorf("got %d final checks, want 3", checked)
	}
}

package onceproof

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestBoundaryReplaysEachOccurrenceAlongsideHTTP(t *testing.T) {
	var traces []string
	StrictFunc(t, func(t *testing.T, run *Run) func(context.Context) error {
		published := run.Boundary("published")
		persisted := run.Boundary("persist")
		run.TrustKeys("pay.test")
		var attempts []string
		run.Responses.HandleFunc("POST pay.test/", func(_ http.ResponseWriter, req *http.Request) {
			attempts = append(attempts, req.URL.Path)
		})
		ledger := map[string]bool{}
		run.Count("order events", func() int { return len(ledger) })
		commit := func(event string, accepted func()) {
			ledger[event] = true
			attempts = append(attempts, event)
			accepted()
		}
		t.Cleanup(func() {
			if len(ledger) != 3 || !ledger["paid"] || !ledger["published"] || !ledger["shipped"] {
				t.Errorf("incomplete order ledger: %v", ledger)
			}
			name := t.Name()[strings.LastIndex(t.Name(), "/")+1:]
			traces = append(traces, name+": "+strings.Join(attempts, " "))
		})

		return func(ctx context.Context) error {
			if len(attempts) > 0 {
				attempts = append(attempts, "|")
			}
			if _, err := post(ctx, run.Client, charges, "order-42"); err != nil {
				return err
			}
			commit("paid", persisted)
			commit("published", published)
			if _, err := post(ctx, run.Client, "https://pay.test/shipments", "order-42"); err != nil {
				return err
			}
			commit("shipped", persisted)
			attempts = append(attempts, "done")
			return nil
		}
	})

	const complete = "/charges paid published /shipments shipped done"
	want := []string{
		"normal_run: " + complete,
		"crash_after_the_function: " + complete + " | " + complete,
		"crash_after_boundary_persist_1: /charges paid | " + complete,
		"crash_after_boundary_published_1: /charges paid published | " + complete,
		"crash_after_boundary_persist_2: /charges paid published /shipments shipped | " + complete,
		"crash_after_response_1: /charges | " + complete,
		"crash_after_response_2: /charges paid published /shipments | " + complete,
	}
	if !slices.Equal(traces, want) {
		t.Errorf("delivery traces:\n%s\nwant:\n%s", strings.Join(traces, "\n"), strings.Join(want, "\n"))
	}
}

func TestBoundaryCancellationAroundAcceptance(t *testing.T) {
	got := reports(t, func(_ *testing.T, run *Run) func(context.Context) error {
		accepted := run.Boundary("accepted")
		commits := 0
		run.Count("broker events", func() int { return commits })
		publish := func(ctx context.Context, cancel context.CancelFunc) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			commits++
			cancel()
			accepted()
			return ctx.Err()
		}
		reconciled := false

		return func(ctx context.Context) error {
			if reconciled {
				return nil
			}
			stopped, stop := context.WithCancel(ctx)
			stop()
			if err := publish(stopped, stop); !errors.Is(err, context.Canceled) {
				return fmt.Errorf("publish before acceptance: got %v, want cancellation", err)
			}
			active, cancel := context.WithCancel(ctx)
			defer cancel()
			if err := publish(active, cancel); !errors.Is(err, context.Canceled) {
				return fmt.Errorf("publish after acceptance: got %v, want cancellation", err)
			}
			// A crash before the worker checks the broker leaves the row pending.
			reconciled = commits > 0
			return ctx.Err()
		}
	})

	want := []string{"boundary accepted 1: broker events 1 2"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBoundaryWithOnlyStateChecks(t *testing.T) {
	var attempts []int
	StrictFunc(t, func(_ *testing.T, run *Run) func(context.Context) error {
		saved := run.Boundary("saved")
		balance, writes, acknowledged := 50, 0, false
		run.Check("account", func() error {
			attempts = append(attempts, writes)
			if balance != 40 || !acknowledged {
				return fmt.Errorf("balance=%d acknowledged=%v, want 40 and acknowledged", balance, acknowledged)
			}
			return nil
		})

		return func(context.Context) error {
			if !acknowledged {
				writes++
				balance = 40
				saved()
				acknowledged = true
			}
			return nil
		}
	})

	if !slices.Equal(attempts, []int{1, 1, 2}) {
		t.Fatalf("write attempts %v, want a repeated assignment only after the interrupted save", attempts)
	}
}

func TestBoundaryWithOnlyHTTPWrites(t *testing.T) {
	var attempts []int
	StrictFunc(t, func(t *testing.T, run *Run) func(context.Context) error {
		saved := run.Boundary("saved")
		run.TrustKeys("pay.test")
		writes := 0
		run.Responses.HandleFunc("POST pay.test/charges", func(http.ResponseWriter, *http.Request) {
			writes++
		})
		t.Cleanup(func() { attempts = append(attempts, writes) })
		sent := false

		return func(ctx context.Context) error {
			if sent {
				return nil
			}
			if _, err := post(ctx, run.Client, charges, "order-42"); err != nil {
				return err
			}
			saved()
			sent = true
			return nil
		}
	})

	if !slices.Equal(attempts, []int{1, 1, 2, 2}) {
		t.Fatalf("got %v HTTP writes, want two attempts only for the save and response interruptions", attempts)
	}
}

package onceproof

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

func TestLoseResponseTargetsOnlyFirstSuccessfulWrite(t *testing.T) {
	const target = charges + "?order=42"
	writes := 0
	run, _ := prepare(t, func(_ *testing.T, run *Run) func(context.Context) error {
		run.Responses.HandleFunc("POST pay.test/charges", func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Query().Get("order") == "42" {
				writes++
				if writes == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
			}
			w.WriteHeader(http.StatusCreated)
		})
		run.LoseResponse("POST", target)
		return func(context.Context) error { return nil }
	})
	run.worker.Start(nil)
	for _, step := range []struct {
		method, url string
		status      int
	}{
		{"GET", target, 200},
		{"PUT", target, 200},
		{"POST", charges + "?order=43", 201},
		{"POST", target, 503},
		{"POST", target + "#client", 0},
		{"POST", target, 201},
	} {
		req, err := http.NewRequestWithContext(t.Context(), step.method, step.url, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := run.Client.Do(req)
		if step.status == 0 {
			var timeout net.Error
			if res != nil || !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &timeout) || !timeout.Timeout() {
				t.Fatalf("expected a timeout, got %v and %v", res, err)
			}
			if writes != 2 || t.Context().Err() != nil {
				t.Fatal("the handler must run before the timeout, leaving the parent context active")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != step.status {
			t.Errorf("got %d, want %d", res.StatusCode, step.status)
		}
	}
	if got := run.worker.Turns().Len(); got != 4 {
		t.Errorf("got %d crash points, want 4 delivered write responses", got)
	}
	if got := len(run.requests.all()); got != 6 {
		t.Errorf("recorded %d requests, want all 6", got)
	}
	if err := run.checkState(); err != nil {
		t.Fatal(err)
	}
}

func TestLoseResponseExactlyOnceInParallel(t *testing.T) {
	run, _ := prepare(t, func(_ *testing.T, run *Run) func(context.Context) error {
		run.LoseResponse("POST", charges)
		return func(context.Context) error { return nil }
	})
	var workers sync.WaitGroup
	var errs [4]error
	for i := range errs {
		workers.Go(func() { _, errs[i] = post(t.Context(), run.Client, charges, "order-1") })
	}
	workers.Wait()
	timeouts := 0
	for _, err := range errs {
		if errors.Is(err, context.DeadlineExceeded) {
			timeouts++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if timeouts != 1 {
		t.Fatalf("got %d timeouts, want 1", timeouts)
	}
}

func TestLostReplyInlineRetry(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_LOST_REPLY"); mode != "" {
		Func(t, func(_ *testing.T, run *Run) func(context.Context) error {
			attempts, debits := 0, 0
			run.LoseResponse("POST", charges)
			run.Responses.HandleFunc("POST pay.test/charges", func(_ http.ResponseWriter, req *http.Request) {
				attempts++
				if req.Header.Get("Idempotency-Key") == "" || attempts == 1 {
					debits++
				}
			})
			run.Check("provider ledger", func() error {
				if debits != 1 {
					return fmt.Errorf("got %d debits, want 1", debits)
				}
				return nil
			})
			return func(ctx context.Context) error {
				if mode == "unused" {
					return nil
				}
				key := "order-1"
				if mode == "unsafe" {
					key = ""
				}
				_, err := post(ctx, run.Client, charges, key)
				if errors.Is(err, context.DeadlineExceeded) {
					_, err = post(ctx, run.Client, charges, key)
				}
				return err
			}
		})
		return
	}
	for mode, want := range map[string]string{
		"safe":   "--- PASS: TestLostReplyInlineRetry/crash_after_response_1",
		"unsafe": `Check("provider ledger"): got 2 debits, want 1`,
		"unused": `Check("LoseResponse"): no matching write returned a 2xx response`,
	} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^TestLostReplyInlineRetry$")
			cmd.Env = append(os.Environ(), "ONCEPROOF_LOST_REPLY="+mode)
			out, err := cmd.CombinedOutput()
			if (err == nil) != (mode == "safe") || !strings.Contains(string(out), want) || strings.Contains(string(out), "crash_after_response_2") {
				t.Fatalf("unexpected test outcome %v\n%s", err, out)
			}
		})
	}
}

func TestSetupDoesNotConsumeTimeout(t *testing.T) {
	run, _ := prepare(t, func(t *testing.T, run *Run) func(context.Context) error {
		run.LoseResponse("POST", charges)
		if _, err := post(t.Context(), run.Client, charges, "seed"); err != nil {
			t.Errorf("setup write failed: %v", err)
		}
		return func(context.Context) error { return nil }
	})
	if _, err := post(t.Context(), run.Client, charges, "order-1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected handler timeout, got %v", err)
	}
}

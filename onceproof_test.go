package onceproof

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/endritv/onceproof/internal/effects"
	"github.com/endritv/onceproof/internal/probe"
)

const charges = "https://pay.test/charges"

func post(ctx context.Context, client *http.Client, url, key string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader("{}"))
	if err != nil {
		return "", err
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)

	return string(body), err
}

func reports(t *testing.T, setup func(t *testing.T, run *Run) func(context.Context) error) []string {
	t.Helper()

	var got []string
	checkFunc(t, setup, false, func(_ *testing.T, crash string, repeats []effects.Repeat) {
		for _, r := range repeats {
			got = append(got, fmt.Sprintf("%s: %s %d %d", crash, r.Effect, r.Want, r.Got))
		}
	})

	return got
}

// guarded charges an order that isn't marked as paid, then marks it. The
// whole of it is safe to repeat, but a crash between the two isn't.
func guarded(key string) func(t *testing.T, run *Run) func(context.Context) error {
	return func(_ *testing.T, run *Run) func(context.Context) error {
		paid := false
		return func(ctx context.Context) error {
			if paid {
				return nil
			}
			if _, err := post(ctx, run.Client, charges, key); err != nil {
				return err
			}
			paid = true
			return nil
		}
	}
}

func TestFuncReportsRepeats(t *testing.T) {
	for _, test := range []struct {
		name  string
		setup func(t *testing.T, run *Run) func(context.Context) error
		want  []string
	}{
		{"no key", func(_ *testing.T, run *Run) func(context.Context) error {
			return func(ctx context.Context) error {
				_, err := post(ctx, run.Client, charges, "")
				return err
			}
		}, []string{"the function: POST https://pay.test/charges 1 2"}},
		{"the message's ID as the key", func(_ *testing.T, run *Run) func(context.Context) error {
			return func(ctx context.Context) error {
				_, err := post(ctx, run.Client, charges, "message-1")
				return err
			}
		}, nil},
		{"guarded", guarded(""), []string{"the response to POST https://pay.test/charges: POST https://pay.test/charges 1 2"}},
		{"guarded, with a key", guarded("message-1"), nil},
		{"two guarded requests", func(_ *testing.T, run *Run) func(context.Context) error {
			paid := map[string]bool{}
			return func(ctx context.Context) error {
				for _, order := range []string{"a", "b"} {
					if paid[order] {
						continue
					}
					if _, err := post(ctx, run.Client, "https://pay.test/"+order, ""); err != nil {
						return err
					}
					paid[order] = true
				}
				return nil
			}
		}, []string{
			"the response to POST https://pay.test/a: POST https://pay.test/a 1 2",
			"the response to POST https://pay.test/b: POST https://pay.test/b 1 2",
		}},
		{"a request that only reads", func(_ *testing.T, run *Run) func(context.Context) error {
			return func(context.Context) error {
				response, err := run.Client.Get("https://pay.test/balance")
				if err != nil {
					return err
				}
				return response.Body.Close()
			}
		}, nil},
		{"requests at once", func(_ *testing.T, run *Run) func(context.Context) error {
			return func(ctx context.Context) error {
				var group sync.WaitGroup
				errs := make([]error, 5)
				for i := range errs {
					group.Go(func() { _, errs[i] = post(ctx, run.Client, charges, "") })
				}
				group.Wait()
				return errors.Join(errs...)
			}
		}, []string{"the function: POST https://pay.test/charges 5 10"}},
		{"a request in setup", func(t *testing.T, run *Run) func(context.Context) error {
			if _, err := post(t.Context(), run.Client, charges, ""); err != nil {
				t.Error(err)
			}
			return func(context.Context) error { return nil }
		}, nil},
		{"a custom count", func(_ *testing.T, run *Run) func(context.Context) error {
			texts := 3
			run.Count("text message", func() int { return texts })
			return func(context.Context) error { texts++; return nil }
		}, []string{"the function: text message 1 2"}},
		{"one of two allowed", func(_ *testing.T, run *Run) func(context.Context) error {
			run.Allow("POST https://pay.test/charges")
			return func(ctx context.Context) error {
				_, charge := post(ctx, run.Client, charges, "")
				_, refund := post(ctx, run.Client, "https://pay.test/refunds", "")
				return errors.Join(charge, refund)
			}
		}, []string{"the function: POST https://pay.test/refunds 1 2"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := reports(t, test.setup); !slices.Equal(got, test.want) {
				t.Errorf("got  %q\nwant %q", got, test.want)
			}
		})
	}
}

func TestResponses(t *testing.T) {
	Func(t, func(t *testing.T, run *Run) func(context.Context) error {
		run.Responses.HandleFunc("POST pay.test/charges", func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, "charged %s", body)
		})
		return func(ctx context.Context) error {
			for url, want := range map[string]string{charges: "charged {}", "https://pay.test/other": "", "https://other.test/charges": ""} {
				if got, err := post(ctx, run.Client, url, "message-1"); err != nil || got != want {
					t.Errorf("%s answered %q and the error %v, want %q", url, got, err, want)
				}
			}
			// A client may leave out Host and Body.
			response, err := run.Client.Do(&http.Request{Method: http.MethodPost, URL: &url.URL{Scheme: "https", Host: "pay.test", Path: "/charges"}, Header: http.Header{"Idempotency-Key": {"message-2"}}})
			if err != nil {
				return err
			}
			if response.StatusCode != http.StatusCreated || response.Request == nil {
				t.Errorf("got the status %d for the request %v", response.StatusCode, response.Request)
			}
			return response.Body.Close()
		}
	})
}

func TestClientStopsWithTheContext(t *testing.T) {
	Func(t, func(t *testing.T, run *Run) func(context.Context) error {
		return func(ctx context.Context) error {
			ctx, cancel := context.WithCancel(ctx)
			cancel()
			if _, err := post(ctx, run.Client, charges, ""); !errors.Is(err, context.Canceled) {
				t.Errorf("got the error %v, want context.Canceled", err)
			}
			return nil
		}
	})
}

func TestFuncFailsTheTest(t *testing.T) {
	runs := 0
	setups := map[string]func(run *Run) func(context.Context) error{
		"unsafe": func(run *Run) func(context.Context) error {
			return func(ctx context.Context) error {
				_, err := post(ctx, run.Client, charges, "")
				return err
			}
		},
		"count conflict": func(run *Run) func(context.Context) error {
			run.Count("POST "+charges, func() int { return 0 })
			return guarded("")(nil, run)
		},
		"always fails": func(*Run) func(context.Context) error {
			return func(context.Context) error { return errors.New("card declined") }
		},
		"fails again": func(*Run) func(context.Context) error {
			calls := 0
			return func(context.Context) error {
				if calls++; calls > 1 {
					return errors.New("duplicate order")
				}
				return nil
			}
		},
		"no function": func(*Run) func(context.Context) error { return nil },
		"no work": func(run *Run) func(context.Context) error {
			run.Count("text message", func() int { return 0 })
			return func(context.Context) error { return nil }
		},
		"guarded": func(run *Run) func(context.Context) error { return guarded("")(nil, run) },
		"fails after a crash": func(run *Run) func(context.Context) error {
			started, finished := false, false
			return func(ctx context.Context) error {
				if started && !finished {
					return errors.New("half done")
				}
				started = true
				if _, err := post(ctx, run.Client, charges, "message-1"); err != nil {
					return err
				}
				finished = true
				return nil
			}
		},
		"own goroutine": func(run *Run) func(context.Context) error {
			return func(ctx context.Context) error {
				done := make(chan error)
				go func() {
					_, err := post(ctx, run.Client, charges, "message-1")
					done <- err
				}()
				return <-done
			}
		},
		"recovers": func(run *Run) func(context.Context) error {
			return func(ctx context.Context) error {
				defer func() { _ = recover() }()
				return guarded("")(nil, run)(ctx)
			}
		},
		"panics": func(*Run) func(context.Context) error {
			return func(context.Context) error { panic("a bug of its own") }
		},
		"panics in a later run": func(run *Run) func(context.Context) error {
			runs++
			if runs > 2 {
				return func(context.Context) error { panic("a bug of its own") }
			}
			return func(ctx context.Context) error {
				_, err := post(ctx, run.Client, charges, "message-1")
				return err
			}
		},
		"fewer requests after setup": func(run *Run) func(context.Context) error {
			runs++
			if runs > 2 {
				return func(context.Context) error { return nil }
			}
			return func(ctx context.Context) error {
				_, err := post(ctx, run.Client, charges, "message-1")
				return err
			}
		},
	}
	if name := os.Getenv("ONCEPROOF_SETUP"); name != "" {
		Func(t, func(_ *testing.T, run *Run) func(context.Context) error { return setups[name](run) })
		return
	}

	for name, want := range map[string][]string{
		"unsafe": {
			"--- FAIL: TestFuncFailsTheTest/crash_after_the_function",
			"onceproof: a crash after the function repeats work",
			"POST https://pay.test/charges   expected 1, got 2",
			"Request: send an Idempotency-Key header",
			"onceproof_test.go:",
		},
		"count conflict": {"--- FAIL: TestFuncFailsTheTest/normal_run", `Count("POST https://pay.test/charges") would hide`},
		"always fails":   {"--- FAIL: TestFuncFailsTheTest/normal_run", "fails without a crash", "card declined"},
		"fails again":    {"--- FAIL: TestFuncFailsTheTest/crash_after_the_function", "fails when it runs again", "duplicate order"},
		"guarded": {
			"--- FAIL: TestFuncFailsTheTest/crash_after_response_1",
			"onceproof: a crash after the response to POST https://pay.test/charges repeats work",
			"onceproof_test.go:",
		},
		"fails after a crash":        {"--- FAIL: TestFuncFailsTheTest/crash_after_response_1", "fails when it runs again", "half done"},
		"own goroutine":              {"--- SKIP: TestFuncFailsTheTest/crash_after_response_1", "onceproof: can't crash after the response to POST https://pay.test/charges"},
		"recovers":                   {"--- FAIL: TestFuncFailsTheTest/crash_after_response_1", "recovered from the simulated crash"},
		"no work":                    {"onceproof: saw no work that a crash could repeat in the function", "onceproof_test.go:"},
		"panics":                     {"panic: a bug of its own"},
		"panics in a later run":      {"panic: a bug of its own"},
		"fewer requests after setup": {"--- FAIL: TestFuncFailsTheTest/crash_after_response_1", "doesn't send the same requests in every run"},
		"no function":                {"--- FAIL: TestFuncFailsTheTest/normal_run", "setup returned no function"},
	} {
		t.Run(name, func(t *testing.T) {
			const pattern = "^TestFuncFailsTheTest$"
			setting := "ONCEPROOF_SETUP=" + name
			if strings.HasPrefix(name, "panics") {
				out, err := probe.Process(t, 10*time.Second, pattern, []string{setting})

				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(out, want[0]) {
					t.Fatalf("expected the handler's own panic, got %v\n%s", err, out)
				}
				return
			}
			out, err := runProbe(t, pattern, setting)
			if strings.Contains(out, "panic:") {
				t.Fatalf("unexpected panic outcome for %q\n%s", name, out)
			}
			if passed := name == "own goroutine" || name == "no work"; (err == nil) != passed {
				t.Errorf("the test ended with %v", err)
			}
			for _, line := range want {
				if !strings.Contains(out, line) {
					t.Errorf("the output has no %q", line)
				}
			}
			if t.Failed() {
				t.Logf("%s", out)
			}
		})
	}
}

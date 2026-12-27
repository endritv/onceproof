package onceproof

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
)

func TestBlankKeyDoesNotProtectACharge(t *testing.T) {
	got := reports(t, guarded(" \t "))
	if len(got) != 1 || got[0] != "the response to POST https://pay.test/charges: POST https://pay.test/charges 1 2" {
		t.Errorf("expected a repeated charge after the response, got %q", got)
	}
}

func TestRecorderUsesHTTPDefaults(t *testing.T) {
	Func(t, func(t *testing.T, run *Run) func(context.Context) error {
		run.Responses.HandleFunc("GET pay.test/charges", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Fragment != "" || r.URL.RawFragment != "" {
				t.Errorf("handler received a URL fragment in %s", r.URL)
			}
			w.WriteHeader(http.StatusNoContent)
		})
		return func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, charges+"#%61", nil)
			if err != nil {
				return err
			}
			req.Method = "" // A client may leave Method empty to request a GET.
			response, err := run.Client.Do(req)
			if err != nil {
				return err
			}
			if response.StatusCode != http.StatusNoContent {
				t.Errorf("got status %d, expected the GET handler to answer", response.StatusCode)
			}
			if req.Method != "" || req.URL.Fragment != "a" {
				t.Error("transport changed the caller's request")
			}
			return response.Body.Close()
		}
	})
}

func TestRecorderUsesWireKey(t *testing.T) {
	Func(t, func(t *testing.T, run *Run) func(context.Context) error {
		run.Responses.HandleFunc("POST pay.test/charges", func(_ http.ResponseWriter, r *http.Request) {
			if key := r.Header.Get("Idempotency-Key"); key != "order-1" {
				t.Errorf("handler received key %q, want order-1", key)
			}
		})
		attempt := 0
		return func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, charges, nil)
			if err != nil {
				return err
			}
			attempt++
			if attempt == 1 {
				req.Header["idempotency-key"] = []string{" order-1\t"}
				req.URL.Fragment = "first"
			} else {
				req.Header.Set("Idempotency-Key", "order-1")
			}
			response, err := run.Client.Do(req)
			if err != nil {
				return err
			}
			return response.Body.Close()
		}
	})
}

type trackedBody struct {
	io.Reader
	closes int
}

func (b *trackedBody) Close() error {
	b.closes++
	return nil
}

func TestFailedUploadNeverReachesProvider(t *testing.T) {
	readErr := errors.New("short upload")
	body := &trackedBody{Reader: io.MultiReader(strings.NewReader(`{"amount":`), iotest.ErrReader(readErr))}
	req, err := http.NewRequestWithContext(t.Context(), "POST", charges, body)
	if err != nil {
		t.Fatal(err)
	}
	accepted := 0
	run, _ := prepare(t, func(_ *testing.T, run *Run) func(context.Context) error {
		run.Responses.HandleFunc("POST pay.test/charges", func(http.ResponseWriter, *http.Request) { accepted++ })
		return func(context.Context) error { return nil }
	})
	run.worker.Start(nil)

	response, err := run.Client.Do(req)

	if response != nil || !errors.Is(err, readErr) {
		t.Fatalf("expected the upload error without a response, got %v, %v", response, err)
	}
	if body.closes != 1 || accepted != 0 || len(run.requests.all()) != 0 || run.worker.Turns().Len() != 0 {
		t.Errorf("got %d closes, %d charges, %d recorded requests and %d crash points",
			body.closes, accepted, len(run.requests.all()), run.worker.Turns().Len())
	}
}

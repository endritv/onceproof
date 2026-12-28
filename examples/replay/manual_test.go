package replay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

type crash struct{}

type transport struct {
	handler http.Handler
	after   int
}

func (tr *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	tr.handler.ServeHTTP(w, r)
	if err := r.Body.Close(); err != nil {
		return nil, err
	}
	tr.after--
	if tr.after == 0 {
		panic(crash{})
	}
	return w.Result(), nil
}

func interrupt(t *testing.T, work func(context.Context) error) {
	t.Helper()
	defer func() {
		if p := recover(); p != (crash{}) {
			t.Fatalf("expected the selected interruption, got %v", p)
		}
	}()
	if err := work(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestManual(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after int
	}{
		{"normal", 0},
		{"redelivery", 0},
		{"after_charge", 1},
		{"after_receipt", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			work := f.worker(&http.Client{Transport: &transport{f, tc.after}})

			if tc.after > 0 {
				interrupt(t, work)
			} else if tc.name == "redelivery" {
				if err := work(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if err := work(t.Context()); err != nil {
				t.Fatal(err)
			}

			if err := f.check(); err != nil {
				t.Error(err)
			}
		})
	}
}

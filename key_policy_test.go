package onceproof

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestRunKeyPolicy(t *testing.T) {
	for _, test := range []struct {
		name           string
		change, ignore bool
		want           int
	}{
		{"stable write", false, false, 1},
		{"different payload", true, false, 0},
		{"keys ignored", true, true, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			run, deliver := prepare(t, func(_ *testing.T, run *Run) func(context.Context) error {
				run.CheckKeys()
				if test.ignore {
					run.IgnoreKeys("pay.test")
				}
				body := "one"
				return func(ctx context.Context) error {
					req, err := http.NewRequestWithContext(ctx, "POST", charges, strings.NewReader(body))
					if err != nil {
						return err
					}
					req.Header.Set("Idempotency-Key", "order-1")
					if test.change {
						body = "two"
					}
					res, err := run.Client.Do(req)
					if err != nil {
						return err
					}
					return res.Body.Close()
				}
			})
			for range 2 {
				if err := deliver(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			counts, err := run.countEffects()
			if test.want == 0 {
				if err == nil || !strings.Contains(err.Error(), "different request body") {
					t.Errorf("expected a key conflict, got %v", err)
				}
			} else if err != nil || counts["POST "+charges] != test.want {
				t.Errorf("got %v, %v, want %d charges", counts, err, test.want)
			}
		})
	}
}

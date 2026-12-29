package state

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"os"
	"slices"
	"testing"

	"github.com/endritv/onceproof"
)

type bill struct{ report, account string }

func TestBilledReports(t *testing.T) {
	onceproof.StrictFunc(t, func(_ *testing.T, run *onceproof.Run) func(context.Context) error {
		var paid []bill
		run.TrustKeys("reports.test")
		run.Responses.HandleFunc("POST reports.test/accounts/{account}/reports", func(w http.ResponseWriter, r *http.Request) {
			entry := bill{r.Header.Get("Idempotency-Key"), r.PathValue("account")}
			if !slices.Contains(paid, entry) {
				paid = append(paid, entry)
			}
			w.WriteHeader(http.StatusCreated)
		})
		run.Count("paid reports", func() int { return len(paid) })
		run.Check("billed reports", func() error {
			want := []bill{{"a", "42"}, {"b", "42"}, {"c", "99"}}
			got := slices.Clone(paid)
			slices.SortFunc(got, func(a, b bill) int { return cmp.Compare(a.report, b.report) })
			if !slices.Equal(got, want) {
				return fmt.Errorf("got %v, want %v", got, want)
			}
			return nil
		})

		pending := []bill{{"a", "42"}, {"b", "42"}, {"c", "99"}}
		started := false
		return func(ctx context.Context) error {
			if started && len(pending) > 1 {
				// Keep the in-flight report first. The rest can arrive in any order.
				slices.Reverse(pending[1:])
				if os.Getenv("ONCEPROOF_STATE_UNSAFE") == "1" {
					for i := 1; i < len(pending); i++ {
						pending[i].account = pending[0].account
					}
				}
			}
			started = true
			for len(pending) > 0 {
				if err := pending[0].buy(ctx, run.Client); err != nil {
					return err
				}
				pending = pending[1:]
			}
			return nil
		}
	})
}

func (b bill) buy(ctx context.Context, client *http.Client) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://reports.test/accounts/"+b.account+"/reports", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Idempotency-Key", b.report)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	if err := res.Body.Close(); err != nil {
		return err
	}
	if res.StatusCode != http.StatusCreated {
		return fmt.Errorf("report refused: %s", res.Status)
	}
	return nil
}

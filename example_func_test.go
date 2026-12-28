package onceproof_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/endritv/onceproof"
)

func chargeRequest(ctx context.Context, order string) (*http.Request, error) {
	body := strings.NewReader("order=" + order)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://pay.test/charges", body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Idempotency-Key", "charge-"+order)
	return req, nil
}

func checkCharge(t *testing.T) {
	onceproof.Func(t, func(_ *testing.T, run *onceproof.Run) func(context.Context) error {
		// This provider honours the key throughout the retry window.
		run.TrustKeys("pay.test")
		run.CheckKeys()
		paid := false
		run.Check("order 42", func() error {
			if !paid {
				return errors.New("order still unpaid")
			}
			return nil
		})

		return func(ctx context.Context) error {
			req, err := chargeRequest(ctx, "42")
			if err != nil {
				return err
			}
			response, err := run.Client.Do(req)
			if err != nil {
				return err
			}
			paid = response.StatusCode == http.StatusOK
			return response.Body.Close()
		}
	})
}

// Preview the request without sending it. Call checkCharge(t) from a Go test
// to replay the charge against onceproof's fake HTTP client.
func ExampleFunc() {
	req, err := chargeRequest(context.Background(), "42")
	if err != nil {
		panic(err)
	}
	fmt.Println(req.Method, req.URL, req.Header.Get("Idempotency-Key"))
	// Output: POST https://pay.test/charges charge-42
}

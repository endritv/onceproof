// Package timeout tests a charge that succeeds before its reply is lost.
package timeout

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/endritv/onceproof"
	"github.com/endritv/onceproof/laravelgo"
	laravel "go.laravel.com"
	"go.laravel.com/httpclient"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
)

const endpoint = "https://api.pay.test/v1/charges"

// ledger models a provider that charges once per key and always charges
// unkeyed requests. Each test run starts with an empty ledger.
type ledger struct {
	attempts, charges int
	paid              map[string]bool
}

func (l *ledger) charge(key string) {
	l.attempts++
	if key == "" || !l.paid[key] {
		l.paid[key] = true
		l.charges++
	}
}

// Even the baseline retries a lost reply. Check the actual number of
// charges so a double debit in that baseline cannot pass unnoticed.
func (l *ledger) check() error {
	if l.attempts < 2 || l.charges != 1 {
		return fmt.Errorf("got %d attempts and %d charges, want a retry and one charge", l.attempts, l.charges)
	}
	return nil
}

func TestLostPaymentReply(t *testing.T) {
	onceproof.StrictFunc(t, func(_ *testing.T, run *onceproof.Run) func(context.Context) error {
		provider := &ledger{paid: map[string]bool{}}
		run.Responses.HandleFunc("POST api.pay.test/v1/charges", func(w http.ResponseWriter, r *http.Request) {
			provider.charge(r.Header.Get("Idempotency-Key"))
			w.WriteHeader(http.StatusCreated)
		})
		run.TrustKeys("api.pay.test")
		run.LoseResponse(http.MethodPost, endpoint)
		run.Check("provider", provider.check)

		return func(ctx context.Context) error {
			err := charge(ctx, run.Client, "order-42")
			if errors.Is(err, context.DeadlineExceeded) {
				return charge(ctx, run.Client, "order-42")
			}
			return err
		}
	})
}

func charge(ctx context.Context, client *http.Client, order string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(`{"amount":4900}`))
	if err != nil {
		return err
	}
	req.Header.Set("Idempotency-Key", order)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

type Charge struct{ OrderID string }

func (Charge) JobOptions() queue.Options { return queue.Options{Tries: 3} }

func (j Charge) Handle(ctx context.Context) error {
	_, err := httpclient.Retry(2).Header("Idempotency-Key", j.OrderID).
		JSON(map[string]int{"amount": 4900}).Post(ctx, endpoint)
	return err
}

func TestLostPaymentReplyInJob(t *testing.T) {
	client := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		with = append(with, laraveltest.Env(map[string]string{"DATABASE_URL": ""}))
		return laraveltest.New(t, laravel.Options{Jobs: []any{Charge{}}}, with...)
	}
	laravelgo.StrictJob(t, client, func(app *laravelgo.App) any {
		provider := &ledger{paid: map[string]bool{}}
		app.TrustKeys("api.pay.test")
		app.HTTP.Respond(endpoint, httpclienttest.AnswerFunc(func(req *httpclienttest.Request) httpclienttest.Answer {
			provider.charge(req.Header.Get("Idempotency-Key"))
			if provider.attempts == 1 {
				// The provider committed the first charge, but the client saw
				// a connection error. Laravel retries the HTTP request.
				return httpclienttest.FailedConnection()
			}
			return httpclienttest.Status(http.StatusCreated)
		}))
		app.Check("provider", provider.check)
		return Charge{OrderID: "order-42"}
	})
}

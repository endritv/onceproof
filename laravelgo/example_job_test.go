package laravelgo_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/endritv/onceproof/laravelgo"
	laravel "go.laravel.com"
	"go.laravel.com/httpclient"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
)

type Charge struct{ Order string }

func (Charge) JobOptions() queue.Options { return queue.Options{Tries: 3} }

func (j Charge) key() string { return "charge-" + j.Order }

func (j Charge) Handle(ctx context.Context) error {
	_, err := httpclient.JSON(map[string]string{"order": j.Order}).
		Header("Idempotency-Key", j.key()).
		Post(ctx, "https://pay.test/charges")
	return err
}

func checkJob(t *testing.T) {
	newClient := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
		opts := laravel.Options{Jobs: []any{Charge{}}}
		env := laraveltest.Env(map[string]string{"DATABASE_URL": ""})
		return laraveltest.New(t, opts, append(with, env)...)
	}

	laravelgo.Job(t, newClient, func(app *laravelgo.App) any {
		app.TrustKeys("pay.test")
		app.CheckKeys()
		app.Check("charge", func() error {
			if len(app.HTTP.Sent()) == 0 {
				return errors.New("payment was never requested")
			}
			return nil
		})
		return Charge{Order: "42"}
	})
}

// The job allows redelivery and derives its payment key from the order.
// Call checkJob(t) from a Go test to exercise the queue with a fake HTTP
// provider that honours the key throughout the retry window.
func ExampleJob() {
	job := Charge{Order: "42"}
	fmt.Println("tries:", job.JobOptions().Tries)
	fmt.Println("payment key:", job.key())
	// Output:
	// tries: 3
	// payment key: charge-42
}

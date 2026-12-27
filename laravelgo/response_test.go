package laravelgo

import (
	"slices"
	"testing"

	"go.laravel.com/httpclient"
	"go.laravel.com/httpclienttest"
)

// A failed write gets no response. A later read must not supply its turn.
func TestLostWriteFollowedByRead(t *testing.T) {
	for _, test := range []struct {
		name                string
		attempts, responses int
	}{
		{"connection failure", 1, 0},
		{"recovered on retry", 2, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, err := boot(t, newClient, queuedJobs.recoverer)
			if err != nil {
				t.Fatal(err)
			}
			app.HTTP.Respond("pay.test/charges", httpclienttest.NewSequence(httpclienttest.FailedConnection(), httpclienttest.Status(201)))
			app.worker.Start(nil)
			_, err = httpclient.Retry(test.attempts).Post(app.Context(), "https://pay.test/charges")
			if (err == nil) != (test.responses > 0) {
				t.Fatalf("after %d attempts got %v", test.attempts, err)
			}
			if _, err := httpclient.Get(app.Context(), "https://pay.test/balance"); err != nil {
				t.Fatal(err)
			}
			if got := app.worker.Turns().Len(); got != test.responses {
				t.Errorf("got %d response turns for %d completed writes", got, test.responses)
			}
		})
	}
}

// This replays the same lost reply and subsequent crash as TestKilledWorker.
func TestRetryLostReplyBeforeCrash(t *testing.T) {
	var attempts []int
	StrictJob(t, newClient, func(app *App) any {
		app.TrustKeys("pay.test")
		app.HTTP.Respond("pay.test/charges", httpclienttest.NewSequence(httpclienttest.FailedConnection(), httpclienttest.Status(201), httpclienttest.Status(201)))
		app.Check("requests", func() error { attempts = append(attempts, len(app.HTTP.Sent())); return nil })
		return task{Name: "lost reply"}
	})
	if !slices.Equal(attempts, []int{2, 3, 3}) {
		t.Errorf("got %v attempts, want [2 3 3]", attempts)
	}
}

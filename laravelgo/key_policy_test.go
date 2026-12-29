package laravelgo

import (
	"context"
	"os"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/httpclient"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
)

type keyedCharge struct{ Change bool }

func (keyedCharge) JobOptions() queue.Options { return queue.Options{Tries: 3} }
func (j keyedCharge) Handle(ctx context.Context) error {
	amount := 100
	if j.Change && queue.AttemptOf(ctx).Number() > 1 {
		amount = 200
	}
	_, err := httpclient.JSON(map[string]int{"amount": amount}).Header("Idempotency-Key", "order-1").Post(ctx, "https://pay.test/charges")
	return err
}

func TestJobKeyPolicy(t *testing.T) {
	if name := os.Getenv("ONCEPROOF_KEY_POLICY"); name != "" {
		client := func(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
			return laraveltest.New(t, laravel.Options{Jobs: []any{keyedCharge{}}}, append(with, laraveltest.Env(map[string]string{"DATABASE_URL": ""}))...)
		}
		Job(t, client, func(app *App) any {
			app.CheckKeys()
			if name == "ignored" {
				app.IgnoreKeys("pay.test")
			}
			return keyedCharge{Change: name == "changed"}
		})
		return
	}
	for name, want := range map[string]string{
		"same":    "HTTP write attempts 2, effects counted 1",
		"changed": "POST https://pay.test/charges reused an Idempotency-Key with a different request body",
		"ignored": "POST https://pay.test/charges   expected 1, got 2",
	} {
		t.Run(name, func(t *testing.T) {
			out, err := runProbe(t, "^TestJobKeyPolicy$", "ONCEPROOF_KEY_POLICY="+name)
			if name == "ignored" && (!strings.Contains(out, "IgnoreKeys") || strings.Contains(out, "Request: send") || strings.Contains(out, "order-1")) {
				t.Errorf("misleading advice or exposed key\n%s", out)
			}
			if (err == nil) != (name == "same") || !strings.Contains(out, want) {
				t.Fatalf("expected %q, got %v\n%s", want, err, out)
			}
		})
	}
}

func TestWorkflowRequestAdvice(t *testing.T) {
	if name := os.Getenv("ONCEPROOF_WORKFLOW_ADVICE"); name != "" {
		StrictWorkflow(t, newClient, func(app *App) any {
			if name == "stable key" {
				app.IgnoreKeys("pay.test")
			} else {
				app.TrustKeys("pay.test")
			}
			return scenario{Name: name}
		})
		return
	}
	for name, want := range map[string]string{"stable key": "IgnoreKeys", "new key each try": "different keys"} {
		t.Run(name, func(t *testing.T) {
			out, err := runProbe(t, "^TestWorkflowRequestAdvice$", "ONCEPROOF_WORKFLOW_ADVICE="+name)
			if err == nil || !strings.Contains(out, "POST https://pay.test/charges   expected 1, got 2") ||
				!strings.Contains(out, want) || strings.Contains(out, "Request: send") {
				t.Fatalf("expected %q, got %v\n%s", want, err, out)
			}
		})
	}
}

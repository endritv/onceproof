// These public-API probes include intentional failures. Run check-retries.sh
// to verify the outcome of each case against either v0.1.0 or the checkout.
package retries

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/endritv/onceproof"
	"github.com/endritv/onceproof/laravelgo"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/httpclient"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/workflow"
)

const charges = "https://pay.test/charges"

func TestHandler(t *testing.T) {
	for _, name := range []string{"blank", "stable", "padded", "fragment", "lowercase", "get", "unkeyed", "allow", "collision", "put"} {
		t.Run(name, func(t *testing.T) {
			onceproof.Func(t, func(t *testing.T, run *onceproof.Run) func(context.Context) error {
				attempt := 0
				if name == "collision" {
					run.Count("POST "+charges, func() int { return 0 })
				}
				if name == "allow" {
					run.Allow("POST https://hooks.test/retried")
				}
				return func(ctx context.Context) error {
					attempt++
					method, address, key, body := "POST", charges, "order_12", ""
					switch name {
					case "put":
						// The first body happens to match the retry's key.
						method, address, key, body = "PUT", "https://pay.test/state", "", "pending"
						if attempt > 1 {
							key, body = "pending", "paid"
						}
					case "blank":
						key = " \t "
					case "padded":
						if attempt == 1 {
							key = "  order_12\t"
						}
					case "fragment":
						address += fmt.Sprintf("#try%d", attempt)
					case "unkeyed", "collision":
						key = ""
					case "allow":
						if attempt > 1 {
							address = "https://hooks.test/retried"
							key = ""
						}
					}
					req, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
					if err != nil {
						return err
					}
					if name == "get" {
						req.Method = ""
						key = ""
					}
					if name == "lowercase" {
						req.Header["idempotency-key"] = []string{key}
					} else if key != "" {
						req.Header.Set("Idempotency-Key", key)
					}
					res, err := run.Client.Do(req)
					if err != nil {
						return err
					}
					return res.Body.Close()
				}
			})
		})
	}
}

type Charge struct {
	Key      string
	Fragment bool
}

func (j Charge) JobOptions() queue.Options { return queue.Options{Tries: 3} }
func (j Charge) Handle(ctx context.Context) error {
	address := charges
	if j.Fragment {
		address += fmt.Sprintf("#try%d", queue.AttemptOf(ctx).Number())
	}
	_, err := httpclient.JSON(map[string]int{"amount": 4900}).Header("Idempotency-Key", j.Key).Post(ctx, address)
	return err
}

type Checkout struct{ Key string }

func (c Checkout) Handle(run *workflow.Run) error {
	return run.Do("charge", func(ctx context.Context) error {
		_, err := httpclient.JSON(map[string]int{"amount": 4900}).Header("Idempotency-Key", c.Key).Post(ctx, charges)
		return err
	})
}

func client(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	return laraveltest.New(t, laravel.Options{
		Drivers:   []db.Driver{sqlite.Driver},
		Jobs:      []any{Charge{}},
		Workflows: []any{Checkout{}},
		Migrations: []db.Migration{
			{Name: "queue_tables", Run: queue.CreateTables},
			{Name: "workflow_tables", Run: workflow.CreateTables},
		},
	},
		append(with, laraveltest.RefreshDatabase, laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}))...)
}

func TestJob(t *testing.T) {
	for name, job := range map[string]Charge{
		"blank":    {Key: " \t "},
		"unkeyed":  {},
		"stable":   {Key: "order_12"},
		"fragment": {Key: "order_12", Fragment: true},
	} {
		t.Run(name, func(t *testing.T) { laravelgo.Job(t, client, func(*laravelgo.App) any { return job }) })
	}
}

func TestWorkflow(t *testing.T) {
	for name, key := range map[string]string{"blank": " \t ", "unkeyed": "", "stable": "order_12", "collision": ""} {
		t.Run(name, func(t *testing.T) {
			laravelgo.Workflow(t, client, func(app *laravelgo.App) any {
				if name == "collision" {
					app.Count("POST "+charges, func() int { return 0 })
				}
				return Checkout{Key: key}
			})
		})
	}
}

package laravelgo

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/workflow"
)

// A duplicate debit changes an existing balance without adding any rows.
type debit struct{ Guarded bool }

func (debit) JobOptions() queue.Options { return queue.Options{Tries: 3} }

func (d debit) Handle(ctx context.Context) error {
	query := "update balances set amount = amount - 10"
	if d.Guarded {
		query += " where amount = 100"
	}
	_, err := db.Exec(ctx, query)
	return err
}

type billing struct{ Guarded bool }

func (b billing) Handle(run *workflow.Run) error {
	return run.Do("debit", debit(b).Handle)
}

func balanceClient(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	opts := options()
	opts.Jobs = append(opts.Jobs, debit{})
	opts.Workflows = append(opts.Workflows, billing{})
	return laraveltest.New(t, opts, append(with, onDatabase, laraveltest.RefreshDatabase)...)
}

func TestCheckBalance(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_BALANCE"); mode != "" {
		setup := func(app *App) any {
			ctx := app.Context()
			if _, err := db.Exec(ctx, "insert into balances (amount) values (100)"); err != nil {
				t.Error(err)
			}
			app.Check("balance", func() error {
				balance, err := db.SelectOne[int](ctx, "select amount from balances")
				if err != nil {
					return err
				}
				if balance != 90 {
					return fmt.Errorf("balance is %d, want 90", balance)
				}
				return nil
			})
			guarded := strings.HasSuffix(mode, "guarded")
			if strings.HasPrefix(mode, "job") {
				return debit{Guarded: guarded}
			}
			return billing{Guarded: guarded}
		}
		if strings.HasPrefix(mode, "job") {
			Job(t, balanceClient, setup)
		} else {
			Workflow(t, balanceClient, setup)
		}
		return
	}

	for _, mode := range []string{"job", "workflow", "job-guarded", "workflow-guarded"} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestCheckBalance$", "-test.v")
			cmd.Env = append(os.Environ(), "ONCEPROOF_BALANCE="+mode)
			out, err := cmd.CombinedOutput()
			if strings.HasSuffix(mode, "guarded") {
				if err != nil || !strings.Contains(string(out), "--- PASS: TestCheckBalance/crash_after_") {
					t.Fatalf("expected one debit: %v\n%s", err, out)
				}
			} else if err == nil || !strings.Contains(string(out), `Check("balance"): balance is 80, want 90`) {
				t.Fatalf("expected a double debit: %v\n%s", err, out)
			}
		})
	}
}

// Laravel reuses migrated PostgreSQL and MySQL databases across clients.
// A balance check must work even if a regular client created the schema.
func TestBalanceAfterOrdinaryClient(t *testing.T) {
	t.Run("ordinary client", func(t *testing.T) {
		client := newClient(t)

		_, err := db.Exec(client.Context(), "insert into balances (amount) values (100)")

		if err != nil {
			t.Fatalf("shared migrations must create balances: %v", err)
		}
	})
	t.Run("next checkout", func(t *testing.T) {
		client := balanceClient(t)

		rows, err := db.Table("balances").Count(client.Context())

		if err != nil || rows != 0 {
			t.Fatalf("expected the previous balance to roll back, got %d rows and error %v", rows, err)
		}
	})
}

---
name: onceproof
description: Write or debug retry and idempotency tests with onceproof for Go functions, HTTP handlers, Laravel Go queued jobs and workflows. Use when a crash or redelivery might duplicate a charge, lose an effect or leave the wrong saved state.
---

# Test a retry with onceproof

Identify the operation that can run twice and the outcome that must happen
once. Ask which identifier survives redelivery and what the provider actually
guarantees. Test the application's real entry point with a fresh fixture for
each run. Keep durable state across attempts within that run.

Use fake providers, isolated test databases and test data only. Inject
`run.Client` in Go or use Laravel's test HTTP client. Replace SDKs, direct
network calls and other external effects with local fakes before running.
Never send real payments or mail.

## Choose the smallest test

Inspect the project's `go.mod` and `go version` first. For one known error
or a transaction rollback, prefer a focused Go test. Choose onceproof when
the same outcome must hold across redelivery or several write responses.

- Use `StrictFunc` for Go handlers, `StrictJob` or `StrictWorkflow` for
  Laravel Go. Test an unknown provider with `IgnoreKeys`. A new key on
  retry and a changed payload under one key are different defects.
- For a lost successful reply, use `LoseResponse` on the Go client and
  check the fake's ledger even on the baseline. For overlapping deliveries
  use `Concurrent` with `Rendezvous` and a thread-safe fake.
- Check the actual recipient or destination ID. Strict HTTP counts can
  match even if a retry targets depot 43 instead of 42. Report names
  normalize numeric path segments and omit queries. Counting an SDK call
  does not inject a crash inside it.
- **Core RC.2, plain Go.** For an accepted publish or successful commit
  before acknowledgement, check `go doc github.com/endritv/onceproof.Run.Boundary`
  in the target module. Core v0.2.2 and v1.0.0-rc.1 lack this method.
  On those versions, test the gap with a manual fake and explicit retry.
  When available, create a fresh hook in each `StrictFunc` setup and call
  it inline in the fake after acceptance. Count effects and verify exact
  IDs and retained state independently. See the
  [outbox example](https://github.com/endritv/onceproof/tree/main/examples/outbox).
  Keep real process death and lock recovery in separate process tests.

See the [runnable use cases](https://github.com/endritv/onceproof#when-to-use-onceproof).
Keep existing project versions unless an upgrade is requested. The examples
use v0.2.2. The `v1.0.0-rc.2` prerelease covers core and its optional CLI.
The Laravel Go adapter stays at v0.2.2.

To try either example independently, start in an empty directory and run
`go mod init example.org/retry`. The commands below modify module files.
Use the project's existing dependencies when possible.

### Go function with Go 1.25 or newer

Run `go get github.com/endritv/onceproof@v0.2.2`. Save as `charge_test.go`.

```go
package retry

import (
	"context"
	"net/http"
	"testing"

	"github.com/endritv/onceproof"
)

func TestCharge(t *testing.T) {
	onceproof.StrictFunc(t, func(t *testing.T, run *onceproof.Run) func(context.Context) error {
		run.TrustKeys("pay.test")

		return func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, "POST", "https://pay.test/charges", nil)
			if err != nil {
				return err
			}
			req.Header.Set("Idempotency-Key", "charge-order-42")
			res, err := run.Client.Do(req)
			if err != nil {
				return err
			}
			return res.Body.Close()
		}
	})
}
```

Run `go test -count=1 -v -run '^TestCharge$' .`. Remove the header line in
this example and rerun. Expect `POST https://pay.test/charges` with
`expected 1, got 2`. Restore the key and verify the replay passes. In the
application, call its handler inside the returned function and derive the key
from the operation ID. A constant key shared across orders is unsafe.

### Laravel Go job and workflow with Go 1.27.1 or newer

**In an existing app**, use the project's test client and database driver.
If the adapter is missing, run `go get github.com/endritv/onceproof/laravelgo@v0.2.2`.
Compare `go list -m go.laravel.com` before and after the install and review
`go.mod` and `go.sum`. SQLite belongs to the framework module. Pinning its
package to an older version can downgrade the whole app.

**Only in a new disposable module**, run
`go get github.com/endritv/onceproof/laravelgo@v0.2.2 go.laravel.com/db/sqlite@v0.5.0`.
This selects core v0.2.2 and Laravel Go v0.5.0. The published adapter
declares Go 1.27. Use Go 1.27.1 or newer to avoid a
[`database/sql` deadlock](https://github.com/golang/go/issues/81151)
in 1.27.0. Save the demo as `delivery_test.go`.

```go
package retry

import (
	"context"
	"testing"

	"github.com/endritv/onceproof/laravelgo"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/httpclient"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/workflow"
)

type Charge struct{ Order string }

func (Charge) JobOptions() queue.Options { return queue.Options{Tries: 3} }

func (c Charge) Handle(ctx context.Context) error {
	_, err := httpclient.JSON(map[string]string{"order": c.Order}).
		Header("Idempotency-Key", "charge-"+c.Order).
		Post(ctx, "https://pay.test/charges")
	return err
}

type Checkout struct{ Order string }

func (c Checkout) Handle(run *workflow.Run) error {
	return run.Do("charge", Charge{Order: c.Order}.Handle)
}

func newClient(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	opts := laravel.Options{
		Drivers:   []db.Driver{sqlite.Driver},
		Jobs:      []any{Charge{}},
		Workflows: []any{Checkout{}},
		Migrations: []db.Migration{
			{Name: "queue_tables", Run: queue.CreateTables},
			{Name: "workflow_tables", Run: workflow.CreateTables},
		},
	}
	env := laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"})
	return laraveltest.New(t, opts, append(with, laraveltest.RefreshDatabase, env)...)
}

func TestJob(t *testing.T) {
	laravelgo.StrictJob(t, newClient, func(app *laravelgo.App) any {
		app.TrustKeys("pay.test")
		return Charge{Order: "42"}
	})
}

func TestWorkflow(t *testing.T) {
	laravelgo.StrictWorkflow(t, newClient, func(app *laravelgo.App) any {
		app.TrustKeys("pay.test")
		return Checkout{Order: "42"}
	})
}
```

Run `go test -count=1 -v -run '^Test(Job|Workflow)$' .`. Remove the
`Header(...).` line to expose both duplicates, then restore it. For a real
app, pass its test client factory, forward all test options and return the
registered job or workflow. For `StrictJob`, the job options must allow
`Tries > 1` or `RetryFor > 0`, with `MaxErrors != 1`. A workflow can use
`workflow.CurrentStep(ctx).Key` for one operation within that step.

## Interpret the replay

- Run the entire parent test. A filter can omit the baseline or a crash point.
  Strict mode fails incomplete replays and missing effects. Identify the
  failing crash point and compare expected and observed counts.
- The examples model a provider that honors keys. Only use `TrustKeys` for
  the exact host (including port) if that guarantee covers the retry window.
  Keep the payload byte-stable. Use `IgnoreKeys` to model a provider that
  ignores the header. Only use `app.TrustEmailIDs()` for a matching mail
  guarantee. Fakes receive every attempt and cannot verify a live contract.
- If the provider ignores keys, inspect its accepted writes and reconcile
  the first attempt. A stable header alone cannot prevent a second debit.
  When keys differ, first verify that the requests retry the same operation.
- Counts can miss a bad baseline or an update to an existing row. Use
  `Check` to assert the required outcome even in the normal run and
  `Snapshot` to compare selected saved values across runs. Compare the
  accepted (report, account) pairs against the expected pairs. Sort a copy
  if order can change. Preserve multiplicity. For rewards, read the saved
  points for the invoice. See [both cases](https://github.com/endritv/onceproof/tree/main/examples/state).
  Register `Count` once per
  fake effect on the setup goroutine. Both modules reject duplicate names,
  blank names and nil callbacks in v0.2.2. Older versions can silently hide
  an effect. No automatic SDK interception or crash between arbitrary
  database writes is provided. With core RC.2, a test-only unary client interceptor
  can call `Run.Boundary` after the selected write succeeds on the delivery
  goroutine. [The outbox guide](https://github.com/endritv/onceproof/tree/main/examples/outbox)
  shows how to check the provider ledger and the local acknowledgement.
- With core RC.2, `ONCEPROOF_EVENTS=v1 go test -count=1 -json` emits experimental
  [retry attributes](https://github.com/endritv/onceproof/blob/main/docs/events.md).
  Match the exact package and parent. Check the plan and the terminal
  results, including skips. A missing plan gives no evidence of a replay.
- To require a replay, the experimental [CLI](https://github.com/endritv/onceproof/blob/main/docs/cli.md)
  runs one full parent in the current trusted package on Linux or macOS.
  It needs v1 events. If the test passes without a plan, report missing
  evidence. Check the installed versions before suggesting an upgrade.
  The published adapter lacks the checkout's job and workflow issue codes.
  For example, in `examples/outbox` use
  `onceproof -json -require crash_after_boundary_published_1 TestBoundary`.
  Only exit 0 with a passing summary confirms the replay. Keep the full suite.
- Report the command, crash point, unsafe result, corrected result and any
  assumptions. A passing test covers only the exercised paths.

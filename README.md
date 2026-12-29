# onceproof

[![tests](https://github.com/endritv/onceproof/actions/workflows/tests.yml/badge.svg)](https://github.com/endritv/onceproof/actions/workflows/tests.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/endritv/onceproof.svg)](https://pkg.go.dev/github.com/endritv/onceproof)
[![MIT license](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

Crash it in a test, not in production.

Your worker charges a card, then dies before it can save that. The queue runs
the job again and the customer pays twice. onceproof makes that crash happen in
a Go test. It flags work it observes more often on retry than in a normal run.

It works with any Go function, and with workflows and queued jobs in
[Laravel Go](https://go.laravel.com).

## Try a crash

With Go 1.27.1 or newer, run these commands one at a time. The examples
use a fake payment service, fake mail and in-memory SQLite.

```bash
git clone https://github.com/endritv/onceproof.git
cd onceproof/examples
go test -count=1 -v ./broken
go test -count=1 -v ./fixed
```

The [broken checkout](examples/broken/checkout.go) fails on purpose. Look for
`expected 1, got 2` on the charge and the receipt in separate crash replays.
The [fixed checkout](examples/fixed/checkout.go) reuses each step's key on
retry. The fakes still receive every attempt. onceproof counts one effect
per key, assuming the providers honor those keys.

## When to use onceproof

For one known failure, a table-driven Go test is often enough. For example,
make a database write fail and assert that the transaction rolls back.

Now consider a worker that charges an order and sends a receipt. You or a
coding agent can write a test for each point where the worker could stop.
What happens when someone adds a shipping request? A fixed table still
checks the original cases. When onceproof observes the third HTTP write
through the test client, it adds a replay after that response. You still
decide what a correct shipment looks like.

[Run both tests on the same checkout](examples/replay). They share a fake
provider and a final ledger check. Add the missing shipment case to the
manual table and both tests catch the duplicate.

| What could go wrong? | Failure to exercise | What to check | Runnable example |
|---|---|---|---|
| Customer charged twice | Stop after the charge response, before saving `paid` | `Workflow` reports the extra charge on retry | [Broken](examples/broken/checkout.go) and [fixed](examples/fixed/checkout.go) checkout |
| Provider ignores the key or the retry generates a new one | Redeliver the same order | Use `IgnoreKeys` if the provider does no deduplication. A fresh key counts as another charge. Use `CheckKeys` for a changed body under the same key. | [Job policies](laravelgo/key_policy_test.go) and [workflow keys](laravelgo/workflow_test.go) |
| Receipt missing or payment stuck at `started` | Resume a partially processed order | `StrictFunc` checks missing work. `Check` verifies the receipt and `Snapshot` compares the final status. | [Order state](examples/state/state_test.go) |
| Charge succeeded but the reply was lost | Use `LoseResponse` to return a timeout after the fake accepts the write | Check the provider ledger for one debit, even on the normal run | [Lost payment reply](examples/timeout/timeout_test.go) |
| Two workers both see an unsent receipt | Use `Concurrent` and `Rendezvous` to align the reads | `Count` should see one send after both workers finish | [Overlapping deliveries](examples/overlap/receipt_test.go) |
| A broker accepts a publish before the relay records success | Call `Run.Boundary` in a fake after acceptance (main only) | Count committed events and check their IDs and the sent flag | [Outbox relay](examples/outbox) |
| Three reports are paid, but one goes to the wrong account | Interrupt the worker after a paid response and let the remaining queue reorder | `Check` the accepted report and account pairs, including repeats | [Report billing](examples/state/reports_test.go) |
| A workflow credits the same invoice twice | Replay a Laravel workflow after the reward step | `Check` the points stored on the invoice. The row count stays at one. | [Invoice points](examples/state/points_test.go) |
| Retry hits the wrong region | Change the query on retry under an allowed repeat | `Check` the fake's actual targets. The report name omits the query. | [Cache invalidation](contract_test.go) |

Run these from the repository root with Go 1.27.1 or newer. Leave
`ONCEPROOF_DATABASE` unset to use disposable SQLite. The regression tests
pass when the unsafe cases fail for the expected reason.

```sh
go -C examples test -race -count=1 -v ./replay ./state ./timeout ./overlap ./outbox
go -C laravelgo test -count=1 -v -run '^TestJobKeyPolicy$|^TestWorkflowReportsRepeats$/^new_key_each_try$' .
go test -count=1 -v -run '^TestAllowedInvalidation$' .
```

For a missing-receipt experiment, change the early return in
[`checkout`](examples/state/state_test.go) from `*status == "paid"` to
`*status != "new"` in a disposable copy. Run
`go -C examples test -count=1 -v -run '^TestCheckout$' ./state`.
The first charge response interrupts the worker while the order is
`started`. The retry returns early. Look for `SDK receipt   expected 1, got 0`
and `Snapshot("order") differs`. Restore the original guard and rerun to
see the test pass.

## Use onceproof with Codex or Claude Code

Use the [onceproof skill](skills/onceproof/SKILL.md) when a Go handler,
Laravel Go job or workflow might repeat a write or lose work after a crash.
It walks the agent through a failing test and a safe control with fake
providers. The skill and the Go library are separate installs.

In your project, use the [Skills CLI](https://skills.sh/docs) to choose an agent.

```bash
npx skills add endritv/onceproof --skill onceproof
```

Or target a specific agent with one of these commands.

```bash
npx skills add endritv/onceproof --skill onceproof --project --agent codex
npx skills add endritv/onceproof --skill onceproof --project --agent claude-code
```

Start a session in the project and try one of these prompts.

- **Codex** — `$onceproof Test my Go handler for a duplicate charge after a crash. Use a fake provider and show the failure before the fix.`
- **Claude Code** — `/onceproof Test my Laravel Go job for a missing receipt after redelivery. Check the saved order as well as the HTTP calls.`

In strict mode, declare `TrustKeys` only when the provider honors the key
for the entire retry window. Use `IgnoreKeys` to test what happens if it
ignores the key. A passing fake cannot verify that guarantee.

## Install

For plain Go, install the core module with Go 1.25 or newer.

```bash
go get github.com/endritv/onceproof@v0.2.2
```

To try the [core v1 release candidate](https://github.com/endritv/onceproof/releases/tag/v1.0.0-rc.1),
use `go get github.com/endritv/onceproof@v1.0.0-rc.1` instead. The import
path is unchanged. The Laravel Go adapter has its own release cycle.

For Laravel Go, use Go 1.27.1 or newer. In an existing
application, install just the adapter and check the selected versions.

```bash
go list -m go.laravel.com
go get github.com/endritv/onceproof/laravelgo@v0.2.2
go list -m go.laravel.com github.com/endritv/onceproof/laravelgo github.com/endritv/onceproof
```

Review the changes to `go.mod` and `go.sum`. The SQLite driver is part of
`go.laravel.com`. Pinning the driver to v0.5.0 in a v0.6.0 app downgrades
the entire framework. Reserve that pin for the [standalone skill demo](skills/onceproof/SKILL.md).

The adapter selects core v0.2.2 in a new module. Upgrade the adapter as
well as core to get the counter registration fix for Laravel Go jobs and
workflows.

The published adapter v0.2.2 declares Go 1.27. Go 1.27.0 can
[deadlock in `database/sql`](https://github.com/golang/go/issues/81151)
when rows are read and closed concurrently. The adapter on `main` and the
checkout examples require Go 1.27.1 or newer. Core still supports Go 1.25.

For security updates, use the latest patch of a
[supported Go release](https://go.dev/doc/devel/release#policy). Go 1.25
is a compatibility target and no longer receives security fixes.

## Test a Go function

Give your code `run.Client` instead of its usual HTTP client. No real requests
are sent.

```go
func TestChargeSurvivesACrash(t *testing.T) {
	onceproof.Func(t, func(t *testing.T, run *onceproof.Run) func(context.Context) error {
		message := Message{ID: "msg_1", Order: "order_1"}

		return func(ctx context.Context) error {
			return Charge(ctx, run.Client, message)
		}
	})
}
```

Requests get an empty `200 OK`. If your code needs a real answer, add one with
`run.Responses.HandleFunc("POST api.stripe.com/v1/charges", ...)`.

## Test a Laravel workflow or job

Pass the function your app uses to create test clients, and return the workflow
to run. There is nothing to change in your app.

```go
func TestCheckoutSurvivesACrash(t *testing.T) {
	laravelgo.Workflow(t, tests.New, func(app *laravelgo.App) any {
		order := app.Create(factories.Order)

		return workflows.Checkout{OrderID: order.ID}
	})
}
```

For a queued job, use `laravelgo.Job` and return the job. Give it more than
one try so Laravel can retry it. The [job example](examples/job/charge.go)
uses `string(queue.AttemptOf(ctx).ID())` as the key for a single charge. A
separate dispatch gets its own ID. To deduplicate across dispatches, use a
stable business identifier instead.

If the workflow waits for an approval, answer it with `app.Resume(token, value)`.

From the repository root, run the [handler](examples/handler),
[workflow](examples/fixed), [job](examples/job) and other safe examples.

```bash
cd examples
go test -race -v ./handler ./fixed ./job ./state ./timeout ./overlap
```

Run the parent test when rerunning a failure. A subtest filter can omit
a required replay. Strict mode reports this as a failure.

## Read the report

```text
onceproof: a crash after the response to POST https://api.pay.test/v1/charges repeats work
  POST https://api.pay.test/v1/charges   expected 1, got 2
    A write was missing a usable Idempotency-Key.
  Request: send workflow.CurrentStep(ctx).Key as the Idempotency-Key header.
```

The first line names the interruption. The next lines show the extra write
and a possible fix. A key only helps if the provider honors it.

**On main, unreleased.** Reports distinguish a missing or ambiguous key
from different keys sent to the same target. If those writes retry one
operation, reuse its key. Distinct operations still need distinct keys.
With `IgnoreKeys`, check what the fake provider accepted before retrying.
Two attempts can mean one debit or two. Use `Check` on the ledger to tell
which happened. If the report groups different targets, verify the actual
recipient or resource ID.

This report comes from [a checkout that checks whether the order is already
paid](examples/broken/checkout.go) before it charges. That check doesn't help
when the worker dies between the charge and saving it. Here is [the fixed
version](examples/fixed/checkout.go).

Two more things you can do in the setup function:

- `app.Count("text message", count)` checks something onceproof can't see by
  itself, such as calls to an SDK. `count` returns how often it happened so far.
- `app.Allow("POST https://hooks.slack.com/services")` accepts a repeat that you
  know is harmless.

Both also work on `run` in plain Go tests. Give custom counters distinct
names so they cannot mask automatic effects.

## Choose which failures should stop the test

The additional checks below are available starting in v0.2.0.
Replace the entry point and keep the same setup function.

| Scenario | Check for repeats | Also require complete work and explicit provider assumptions |
| --- | --- | --- |
| Go handler after a crash | `onceproof.Func` | `onceproof.StrictFunc` |
| Two deliveries together | `onceproof.Concurrent` | `onceproof.StrictConcurrent` |
| Queued Laravel job | `laravelgo.Job` | `laravelgo.StrictJob` |
| Laravel workflow | `laravelgo.Workflow` | `laravelgo.StrictWorkflow` |

Strict checks fail when a replay loses an effect from the normal run. For
example, a worker can save “started”, charge the card and crash. If the retry
sees “started” and returns early, the receipt is missing. `Allow` permits
extra copies only. Strict checks also fail if a required subtest is skipped
or filtered out, a response cannot be interrupted, or a job allows no retry.
Run the entire parent test.

Keep effect names and URL slugs stable across runs. Report names omit the
query and replace numeric, UUID and ULID path segments with `{id}`. Strict
replays match these names and occurrence counts. Use a separate assertion
if two orders share a report name and the identity of the order matters.

### Declare what the provider guarantees

In setup, use `run` for Go and `app` for Laravel.

```go
run.TrustKeys("api.pay.test")
run.IgnoreKeys("legacy.pay.test:8443")
```

- `TrustKeys` means the service deduplicates that operation for the entire
  retry window. In strict mode, requests that rely on this must have the
  same body bytes. Even a JSON whitespace change counts.
- `IgnoreKeys` models a service that ignores the header. The usual rule for
  identical PUT and DELETE requests still applies. Both settings match
  an exact URL host, including the port, ignoring case.
- If a repeated write needs a key to count once and neither policy is set,
  strict mode fails. The original entry points assume the service honors
  the key and explain that assumption in `go test -v`. Use `CheckKeys()`
  to check payload stability with those entry points.
- Strict Laravel checks count every email attempt unless you call
  `app.TrustEmailIDs()`. Use it only if your provider deduplicates by email ID.

Onceproof recognizes only `Idempotency-Key`. Check the provider's docs.
For example, [PayPal](https://developer.paypal.com/api/rest/reference/idempotency/)
uses `PayPal-Request-Id` on supported operations. Have the fake honor the
documented header and use `Check` to verify what its ledger accepted.

### Check the outcome as well as the count

A second debit can change a balance without adding another row. Register a
`Snapshot` to compare the final value in each replay with the normal run.

```go
run.Snapshot("balance", func() (string, error) {
    return strconv.Itoa(account.Balance), nil
})
run.Check("invoice settled", func() error {
    if !invoice.Paid {
        return errors.New("payment returned but the invoice is still open")
    }
    return nil
})
```

Both checks work with either mode. Read the current database row inside
the callback. Leave timestamps and generated IDs out of the snapshot.
Mismatch reports print the name only. Keep callback errors safe to log.
Use `Check` for a condition that must hold even in the normal run. A snapshot
alone cannot tell you that every run made the same mistake.

[Try two same-count failures](examples/state). One replay bills the wrong
customer for a report. Another leaves 98 points on an invoice that earned
49. Check the accepted IDs and the saved value independently of the number
of writes. If order is irrelevant, sort a copy before comparing. Keep
duplicate entries so a second charge still fails the test.

```sh
go -C examples test -count=1 ./state
ONCEPROOF_STATE_UNSAFE=1 go -C examples test -count=1 -v ./state
```

The second command should fail in `TestBilledReports` and `TestInvoicePoints`.

The [checkout example](examples/state/state_test.go) shows an SDK behind a
small Go interface and a Laravel workflow that reads a saved order. This
pattern also works with a wrapper around a generated gRPC client. Inject a
fake, count its calls with `Count`, and verify their arguments with `Check`.
Register each counter once on the setup goroutine. Starting in v0.2.2,
`Run.Count` and `App.Count` fail setup for duplicate or blank names and nil
callbacks. If two helpers track one effect, register a single callback.
For an accepted unary RPC, [use a test interceptor](examples/outbox#apply-the-same-test-to-a-unary-grpc-write)
to call `Run.Boundary` before the handler saves the acknowledgement (main
only). The library does not intercept RPCs itself.

### Stop a relay after the broker accepts a message

**Main only, unreleased.** Core v0.2.2 and v1.0.0-rc.1 do not include
`Run.Boundary`. The [outbox example](examples/outbox)
shows a relay that marks a row sent after publishing it. A retry after the
relay returns looks safe. A retry just before it marks the row can publish
the event twice.

```go
// In StrictFunc setup, give the fake a hook to call after it commits.
broker.accepted = run.Boundary("published")
run.Count("broker events", func() int { return len(broker.committed) })
```

Create the hook in each setup. Call it on the handler goroutine before
the fake returns success. Each call in the normal delivery gets a separate
crash replay. Check the IDs and final row independently with
`run.Check`. The example includes a manual test for a lost acknowledgement
that returns an error to the caller. A simulated crash interrupts the caller
before it can handle an error. The application handler stays unchanged.
Use a separate process test for actual worker death or lock recovery.

### Lose the reply after a successful payment

```go
run.LoseResponse("POST", "https://api.pay.test/v1/charges")
```

After setup, the first matching 2xx write runs the fake provider and returns
a timeout matching `context.DeadlineExceeded`. The caller's context remains
active. Match the exact URL including its query. Fragments are ignored.
The test fails if the timeout never fires. No crash is scheduled for a
reply that never arrived.

The [two payment examples](examples/timeout/timeout_test.go) retry after
a lost reply. The Laravel job uses `httpclienttest.FailedConnection()` after
recording the debit. Both check the fake ledger for a single debit because
even the normal run retries. Remove the key from either example to see two
debits in that run.

### Force two workers to read before either writes

`Concurrent` and `StrictConcurrent` compare one delivery with two goroutines
sharing a handler. Use thread-safe state and fakes. A simultaneous start
can still let one worker finish before the second reads. In the
[receipt example](examples/overlap/receipt_test.go), `onceproof.Rendezvous(ctx)`
waits for both workers after the read. It returns immediately in a single
delivery. Return its error if the other worker exits or the context is
canceled. Call it in the same order on both workers, without holding a
lock the other worker needs. Run with `go test -race`. This exercises a
chosen schedule and does not inject crashes.

## How it works

Crash tests run the work once to establish a baseline. They replay it after
the function or job finishes, or at workflow step boundaries, and after
observed HTTP write responses. Each replay starts with fresh setup and
keeps that run's state across attempts. The tests compare the result with
the baseline. Counting a custom effect does not add a crash point inside it.

It compares HTTP requests that change something. For Laravel it also compares
emails and new database rows. By default, a single nonblank `Idempotency-Key` counts
once for the same method and target, including the query. URL fragments
stay on the client. Unkeyed PUT and DELETE requests with the same target
and body count once. Verbose output shows HTTP write attempts and counted
effects when they differ. Fakes still receive every attempt.

The crash is simulated, so the test suite also kills real worker processes with
`SIGKILL` and checks that both give the same result.

## Check which replays ran

**On main, experimental.** Set `ONCEPROOF_EVENTS=v1` for opt-in
[Go test attributes](docs/events.md). Go 1.25+ can read them without a
plugin. Core v0.2.2 and v1.0.0-rc.1 and the v0.2.2 adapter predate this format.

```sh
ONCEPROOF_EVENTS=v1 go -C examples test -json -count=1 -run '^TestChargeSurvivesACrash$' ./handler ./job
```

Group results by package and full test name. Require a successful baseline,
every scheduled replay and a passing package. A phase tells you that a
child started. It can still fail or skip.

On Linux and macOS the [optional command](docs/cli.md) can require a
particular replay, even when a misspelled Go filter would pass. From
this checkout, run the full outbox test with the command below.

```sh
bin=$(mktemp -d)
go build -o "$bin/onceproof" ./cmd/onceproof
(cd examples/outbox && "$bin/onceproof" -json -require crash_after_boundary_published_1 TestBoundary)
```

Exit 0 means the selected test and all planned replays passed. Exit 1
means the test failed. Missing evidence or a build error gives exit 2.
Keep running the full Go suite and assert what the provider accepted.

## What it doesn't catch

- Calls that don't go through `run.Client` or Laravel's HTTP client, unless you
  add them with `Count`
- Database updates unless you select state with `Snapshot` or `Check`
- Work missing even in the normal run, unless you assert it with `Check`
- A crash between database writes without an explicit boundary in a test wrapper
- A crash after a request sent from a goroutine your code started itself. The
  test shows this as `SKIP` by default and fails in strict mode.
- The timeout of a workflow that waits, because every wait needs an answer
- Code that your test doesn't reach

An idempotency key only helps if the service honors it for the full retry
window. The fakes cannot verify a provider's retention policy or replay the
provider's original response. Use separate keys for separate operations.
See [the regression plan](plan.md) for reproducible v0.1.0 edge cases.

## Status

Core v1 is in release candidate testing. The [compatibility contract](CONTRACT.md) explains
what normal and strict tests check, how requests are counted and when to
verify business state separately. Even a strict test can miss a request
sent to the wrong numeric ID if the normalized name and count stay the same.

The adapter is versioned separately. It exposes the Laravel Go test client
and is tested with Laravel Go v0.5.0 on SQLite, PostgreSQL 18 and MySQL 8.4.

onceproof is a community package and isn't affiliated with Laravel.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). To report a security problem, see
[SECURITY.md](SECURITY.md). onceproof has an [MIT license](LICENSE).

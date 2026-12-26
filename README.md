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

## Install

For plain Go:

```bash
go get github.com/endritv/onceproof
```

For Laravel Go:

```bash
go get github.com/endritv/onceproof/laravelgo
```

You need Go 1.27 or newer.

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

From a checkout, run the [handler](examples/handler), [workflow](examples/fixed)
and [job](examples/job) with the fake payment service.

```bash
cd examples
go test -v ./handler ./fixed ./job
go test -v ./broken  # intentionally fails for the charge and receipt
```

Run the parent test when rerunning a failure. A subtest filter that omits
the normal run or an earlier required response can cause a `SKIP`.

## Read the report

```text
onceproof: a crash after the response to POST https://api.pay.test/v1/charges repeats work
  POST https://api.pay.test/v1/charges   expected 1, got 2
  Request: send workflow.CurrentStep(ctx).Key as the Idempotency-Key header.
```

The first line says where the worker crashed, and the second what happened
twice. The last one suggests a fix.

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

## Check provider behavior and final state

The following options are available in this checkout after v0.1.0. In
setup, call them on `run` for Go functions or `app` for Laravel.

```go
run.CheckKeys()
run.IgnoreKeys("legacy.pay.test")
run.Check("invoice settled", func() error {
    if !invoice.Paid {
        return errors.New("payment returned but the invoice is still open")
    }
    return nil
})
```

- `CheckKeys` fails on different request body bytes for the same method,
  target and key within a run. Even JSON formatting changes count.
- `IgnoreKeys` models a service that ignores the header. Supply the exact
  host including any port. This takes precedence over `CheckKeys` on that host.
- `Check` evaluates a read-only assertion after the baseline and each successful
  replay. Read the current database row inside the callback to verify updates.
  For example, check that a debit left a balance of 90 even when a worker died
  after a successful payment response and before saving confirmation.

For simultaneous deliveries of a Go handler, pass the same setup function
to `onceproof.Concurrent(t, setup)`. This compares one delivery with two
goroutines released together. Both share a handler, so use concurrency-safe
state and fakes. Run with `go test -race`. This mode does not inject crashes
or explore every possible ordering.

## How it works

onceproof runs your code once to see what it normally does. Then it runs it
again with a crash after each step, and with a crash right after each response.
After every crash it starts the work again, as a real queue would, and compares
the result with the normal run.

It compares HTTP requests that change something. For Laravel it also compares
emails and new database rows. A single nonblank `Idempotency-Key` counts
once for the same method and target, including the query. URL fragments
stay on the client. Unkeyed PUT and DELETE requests with the same target
and body count once. Verbose output shows HTTP write attempts and counted
effects when they differ. Fakes still receive every attempt.

The crash is simulated, so the test suite also kills real worker processes with
`SIGKILL` and checks that both give the same result.

## What it doesn't catch

- Calls that don't go through `run.Client` or Laravel's HTTP client, unless you
  add them with `Count`
- Database updates or missing writes unless checked with `Check`
- A crash between two database writes
- A crash after a request sent from a goroutine your code started itself. The
  test shows this as `SKIP`.
- The timeout of a workflow that waits, because every wait needs an answer
- Code that your test doesn't reach

An idempotency key only helps if the service honors it for the full retry
window. The fakes cannot verify a provider's retention policy or replay the
provider's original response. Use separate keys for separate operations.
See [the regression plan](plan.md) for reproducible v0.1.0 edge cases.

## Status

This is an early version, and the API may change before 1.0. The Laravel module
is tested with Laravel Go 0.5.0 on SQLite, PostgreSQL 18 and MySQL 8.4.

onceproof is a community package and isn't affiliated with Laravel.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). To report a security problem, see
[SECURITY.md](SECURITY.md). onceproof has an [MIT license](LICENSE).

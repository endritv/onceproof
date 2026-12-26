# onceproof

[![tests](https://github.com/endritv/onceproof/actions/workflows/tests.yml/badge.svg)](https://github.com/endritv/onceproof/actions/workflows/tests.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/endritv/onceproof.svg)](https://pkg.go.dev/github.com/endritv/onceproof)
[![MIT license](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

Crash it in a test, not in production.

Your worker charges a card, then dies before it can save that. The queue runs
the job again and the customer pays twice. onceproof makes that crash happen in
a Go test, and the test fails if anything happened twice.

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

For a queued job, use `laravelgo.Job` and return the job. If the workflow waits
for an approval, answer it with `app.Resume(token, value)`.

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

Both also work on `run` in plain Go tests.

## How it works

onceproof runs your code once to see what it normally does. Then it runs it
again with a crash after each step, and with a crash right after each response.
After every crash it starts the work again, as a real queue would, and compares
the result with the normal run.

It compares HTTP requests that change something. For Laravel it also compares
emails and new database rows. Requests with the same idempotency key count
once.

The crash is simulated, so the test suite also kills real worker processes with
`SIGKILL` and checks that both give the same result.

## What it doesn't catch

- Calls that don't go through `run.Client` or Laravel's HTTP client, unless you
  add them with `Count`
- Database rows that changed but weren't added
- A crash between two database writes
- A crash after a request sent from a goroutine your code started itself. The
  test shows this as `SKIP`.
- The timeout of a workflow that waits, because every wait needs an answer
- Code that your test doesn't reach

An idempotency key only helps if the service you call supports it.

## Status

This is an early version, and the API may change before 1.0. The Laravel module
is tested with Laravel Go 0.5.0 on SQLite, PostgreSQL 18 and MySQL 8.4.

onceproof is a community package and isn't affiliated with Laravel.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). To report a security problem, see
[SECURITY.md](SECURITY.md). onceproof has an [MIT license](LICENSE).

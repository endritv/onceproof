# onceproof

[![tests](https://github.com/endritv/onceproof/actions/workflows/tests.yml/badge.svg)](https://github.com/endritv/onceproof/actions/workflows/tests.yml)
[Go reference](https://pkg.go.dev/github.com/endritv/onceproof) · [Testing guide](docs/testing.md) · [Changelog](CHANGELOG.md)

A payment goes through. The worker crashes before it saves the order.
When the queue delivers it again, does the customer pay twice?

onceproof replays your Go function, Laravel Go job or workflow in a test.
It compares each retry with a normal run and reports where work repeated.
Strict mode also flags work the retry missed.

## Try a payment retry

In an empty directory with Go 1.25 or newer, install the stable library.

```sh
go mod init example.org/retry
go get github.com/endritv/onceproof@v0.2.2
```

Save this as `charge_test.go`. The test client handles the request in memory.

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

```sh
go test -count=1 -v -run '^TestCharge$' .
```

The test passes. Remove the `req.Header.Set` line and rerun it. You'll see
`POST https://pay.test/charges   expected 1, got 2`. Restore the line to fix it.

`TrustKeys` assumes the provider honors the key for the whole retry window.
Use `IgnoreKeys` to model a provider that ignores it. Check the fake's ledger
when you need to know what it actually accepted.

## When to use onceproof

For a single known failure, a regular Go test may be enough. If a handler
charges an order and sends a receipt, onceproof retries after each HTTP
write it sees through the test client. [Add a shipping request](examples/replay)
and the test picks up another place to stop.

- [Lost payment reply](examples/timeout/timeout_test.go) · Did the retry debit the account twice?
- [Outbox relay](examples/outbox) · What if the broker accepted a message just before the worker stopped?
- [Saved state](examples/state) · Was the right account billed? Did one invoice earn double points?
- [Overlapping deliveries](examples/overlap/receipt_test.go) · Can two workers send the same receipt?

Use [`Check`](docs/testing.md#check-the-outcome-as-well-as-the-count) for the expected IDs and values. A correct count can hide the
wrong customer. Crashes are simulated. Use a process test for worker death
or lock recovery. See [what the tests cover](CONTRACT.md).

## Laravel Go

Use Go 1.27.1 or newer. Install the adapter separately in your application.

```sh
go get github.com/endritv/onceproof/laravelgo@v0.2.2
```

Try a [queued job](examples/job) or compare the [broken](examples/broken)
and [fixed](examples/fixed) workflows in the [Laravel guide](docs/testing.md#laravel-go).

## Require a replay in CI

Core `v1.0.0-rc.2` is a prerelease. It adds [`Run.Boundary`](examples/outbox) for test fakes,
[Go test attributes](docs/events.md) and an experimental [CLI](docs/cli.md).
To try it on Linux or macOS, run this in the demo directory with the key restored.

```sh
go get github.com/endritv/onceproof@v1.0.0-rc.2
bin=$(mktemp -d)
GOBIN="$bin" go install github.com/endritv/onceproof/cmd/onceproof@v1.0.0-rc.2
"$bin/onceproof" -json -require crash_after_response_1 TestCharge
```

The CLI runs the whole parent test. A failing test exits 1. A passing test
with a missing or skipped replay exits 2, as does a build error. Keep
running your full Go suite.

## Codex and Claude Code

Install the [onceproof skill](skills/onceproof/SKILL.md) in your project.

```sh
npx skills add endritv/onceproof --skill onceproof
```

Start a new session. Use `$onceproof` in Codex or `/onceproof` in Claude Code
and ask it to test a retry with a fake provider, show the duplicate and
verify the fix.

[Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [MIT license](LICENSE)

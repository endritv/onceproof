# Check one retry test from CI

A misspelled `go test -run` filter can return success without running a test.
The optional `onceproof` command also checks that the selected parent ran its
baseline and every planned replay. Use it on a trusted package when a particular
scenario must run. Keep your usual Go suite and race checks.

## Try the broker example

The command and v1 event format are experimental. Both require
a checkout with the new code. Stable v0.2.2 and core v1.0.0-rc.1 lack these
events. Build the Unix command with Go 1.25 or newer. The checkout's
`examples` module needs Go 1.27.1 or newer.

From the repository root on Linux or macOS, run the following commands
individually. The [outbox](../examples/outbox) uses an in-memory broker.

```sh
bin=$(mktemp -d)
go build -buildvcs=false -o "$bin/onceproof" ./cmd/onceproof
cd examples/outbox
ONCEPROOF_OUTBOX_UNSAFE=0 "$bin/onceproof" -require crash_after_boundary_published_1 TestBoundary
ONCEPROOF_OUTBOX_UNSAFE=1 "$bin/onceproof" -json TestBoundary
"$bin/onceproof" -json -require crash_after_boundary_published_1 TestAutomatic
```

1. The deduplicating broker passes. The command exits 0.
2. The unsafe broker accepts the event twice. The command exits 1.
   Look for `check_failed` and `extra_effect` under
   `cases.crash_after_boundary_published_1.issues`.
3. Automatic replay alone passes its Go test. It missed the interruption
   between acceptance and local acknowledgement. The missing required replay
   makes the command exit 2.

For the [Laravel Go queue example](../examples/job), continue in the same shell.

```sh
cd ../job
"$bin/onceproof" -json -timeout 3m TestChargeSurvivesACrash
```

## Use the result

To install the command outside the checkout, use the full commit SHA
of the reviewed main revision. For example, from a clean, pushed checkout
run the following in a fresh shell.

```sh
rev=$(git rev-parse HEAD)
cd "$(mktemp -d)"
GOWORK=off GOTOOLCHAIN=local go install github.com/endritv/onceproof/cmd/onceproof@"$rev"
```

The command ships in the core module. It has no separate module tag.
Install it once and run it from the package that owns the test. Ensure
your Go binary directory is on your PATH. Use `onceproof -h` for options.
If the test passes but the command reports no v1 plan, verify the parent
and check `go list -m github.com/endritv/onceproof`. Select a revision
with [v1 attributes](events.md) in your project before requiring replay
evidence. The command won't upgrade your dependencies.

Use one exact ASCII parent name in the current package. Put flags first.
The command runs the full parent even with `-require`. Use one direct replay
name from that checkout. Subtest names can change across versions.

| Exit | Meaning |
|---|---|
| 0 | The parent, package, baseline and all planned replays passed. Help also exits 0. |
| 1 | The selected Go test failed. Check the failed child and its issue codes before attributing a cause. |
| 2 | Missing, skipped or inconsistent evidence, a build or invocation error, invalid usage or failed output. |
| 124 | The command deadline expired, including build time. It defaults to two minutes. Go's own test timeout still applies. |
| 130 / 143 | The command received an interrupt / termination signal. |

`-json` writes one object for a run. Inspect `package`, `test`, `status`,
`planned` and `cases`. The package is available after a Go package starts.
A child has a Go status, a phase when reported and optional issue codes.
`reason` explains a nonzero result. Invalid usage goes to stderr. Treat
missing output as incomplete. The summary omits Go logs. The package path and test names
remain visible. Use synthetic names and keep secrets out of them. To debug, run the
`rerun` command locally in the same directory with the same fixture settings.
That command prints the original logs.

## Limits

Use fixture data only. The runner starts `go test -json -mod=readonly -count=1` with an anchored
parent filter. It sets `ONCEPROOF_EVENTS=v1`, uses the local Go toolchain and
clears inherited Go flags, including saved filters. It uses your workspace
and environment. Go may download modules, and your tests execute with your
permissions.

The command expects one replay plan with at least one replay and serial direct
children. Nested suites, multiple packages and Go event output over 4 MiB
are unsupported. Direct child names can use ASCII letters, digits, underscores,
periods, hashes and hyphens. A matching name alone cannot establish that
a replay ran.
The command trusts the test's attributes. It cannot find a fault that was
never registered or infer the intended customer from a request count.
Assert the actual outcome with [Check](../CONTRACT.md#state-and-failure-boundaries).

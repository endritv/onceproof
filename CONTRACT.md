# Retry checks and compatibility

This describes the behavior to test before stabilizing either module. Core and
the Laravel Go adapter have separate versions. Both remain pre-v1.

Use a patched Go 1.27 toolchain for Laravel Go. Go 1.27.0 can deadlock in
`database/sql` when reading and closing rows concurrently. See the
[Go 1.27.1 fix](https://github.com/golang/go/issues/81151). Reproduce a
timeout on a patched compiler and keep the original diagnostic.

## Pick a test

| Entry point | Baseline and replay | Regression tests |
|---|---|---|
| `Func`, `StrictFunc` | Run once, then retry after the function and at observed response boundaries | `TestStrictDeliveries`, `TestFilteredCrashChecks` |
| `Concurrent`, `StrictConcurrent` | One call compared with two calls released together, without crash injection | `TestConcurrentFailures`, `TestRendezvousDoubleReceipt` |
| `Job`, `StrictJob` | Dispatch and retry through Laravel's queue worker | `TestJobKeyPolicy`, `TestStrictLaravel` |
| `Workflow`, `StrictWorkflow` | Recover through the workflow engine, including work done before step completion | `TestStrictWorkflowPersistsPayment`, `TestKilledWorker` |

Each subtest gets a fresh setup. Within a replay, keep durable state across
attempts. Create a fresh handler for the next subtest. Use the supplied
`*Run` or `*App` only within its run. Use its configured HTTP client and
register callbacks during setup. Constructing a zero value, copying a live
fixture or replacing its transport can invalidate the test. The embedded
Laravel client exposes framework methods whose compatibility depends on the
selected framework release.

Normal mode checks for **more** effects than the baseline. Strict mode also
rejects missing positive effects, skipped replays and undeclared reliance on
repeated HTTP keys. A failed baseline stops the comparison. Run the full parent
test. A filter can omit a crash point in normal mode. Subtest names and full
diagnostic text are for debugging and may change. Assert the failing scenario
and specific cause in negative tests. A build failure, timeout or panic is
never evidence of a duplicate.

## What counts as one effect

- Inject the fake HTTP client. Empty methods, GET, HEAD and OPTIONS don't count
  as writes. Reusing an idempotency key groups writes by method and full target,
  including query but excluding fragment. A blank or ambiguous key provides
  no protection. An unkeyed PUT or DELETE with identical target and body
  counts once. If the real API behaves differently, check the fake's ledger.
- Normal mode assumes a provider honors repeated keys and logs that assumption.
  `TrustKeys` makes it explicit. Only trust a provider for its guaranteed
  retention window. `IgnoreKeys` uses the unkeyed rules. Match the host
  case-insensitively, including the port. Don't declare both for one host.
  Strict mode and `CheckKeys` reject changed body bytes on keyed retries.
  Neither verifies the real provider. See `TestRunKeyPolicy` and `TestJobKeyPolicy`.
- Reports strip query strings and replace numeric, UUID and ULID path segments
  with `{id}`. For repeats, unmatched paths can be grouped by method and host.
  This can hide a change of recipient or resource. Check identifiers yourself.
  `Allow` permits extra effects under a report name. It does not waive strict
  missing-effect checks or a failing state assertion.
- Laravel counts sent and queued mail. Normal mode groups by nonempty email ID.
  Strict mode counts each attempt unless `TrustEmailIDs` is declared. Give each
  message a distinct ID across message types and recipients. The same ID cannot
  prove equivalent content. See `TestStrictEmailIDsAcrossSentAndQueuedReceipts`.

## State and failure boundaries

- `Count` reads cumulative totals before and after work and can also run between
  steps. Supply a side-effect-free callback and a unique nonblank name. A nil
  callback or invalid registration fails setup. Automatic effect names are
  reserved. See `TestCountRegistration` in both modules.
- Laravel compares row counts in the default database. Updates and compensating
  writes can leave those unchanged. `Snapshot` compares selected string values
  and names across runs. A missing reader, duplicate name or read error fails.
  Differences identify the name without printing the values. `Check` runs
  application assertions on successful work, including the baseline. Keep
  secrets out of callback errors and labels. See `TestCheckBalance` and
  `TestCheckIncompleteOrder`.
- `LoseResponse` on a Go run drops the first matching successful write reply,
  including on the baseline. The fake has processed the request. The caller
  sees a deadline error. Assert the provider ledger independently to catch
  duplicates already present on the baseline. See `TestLostReplyInlineRetry`.
- A simulated panic runs deferred cleanup. An OS kill can leave different
  persisted state. Arbitrary gaps between writes, unobserved SDK calls and
  other goroutines are outside the simulation. With concurrent delivery use
  synchronized fakes and `Rendezvous` for a chosen interleaving. A pass covers
  only the paths and schedules exercised.

## Before changing the API

Run `bash tools/check-api.sh` with a patched Go 1.27 toolchain. It compares
the public packages of each module with its own published baseline, using a
pinned version of Go's apidiff. Keep the two baselines independent when only
one module ships. Update each baseline after verifying its published tag.
Review additive changes too, especially promoted framework methods and
exported fields. A signature comparison cannot catch changes in provider
policy, replay order or diagnostics. Rerun the behavioral tests above and
the [published consumer checks](examples/check-release.sh).

Any change to the default mode, fixture ownership rules or embedded client
requires an explicit compatibility decision and migration notes before v1.

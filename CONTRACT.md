# Retry checks and compatibility

The core v1 design keeps the current exported signatures, fixture fields,
normal defaults and opt-in strict checks. The outcomes and effect names below
are part of that design. Both modules are still pre-v1 and versioned separately.

Core supports Go 1.25 and newer. The published Laravel Go adapter v0.2.2
declares Go 1.27. The next adapter and the integrated examples require Go
1.27.1 or newer because [Go 1.27.0 can deadlock in database/sql](https://github.com/golang/go/issues/81151).
Use a current security patch and keep the original diagnostic if a timeout
recurs.

## Pick a test

| Entry point | Baseline and replay | Regression tests |
|---|---|---|
| `Func`, `StrictFunc` | Run once, then retry after the function and at observed write responses | `TestStrictDeliveries`, `TestFilteredCrashChecks` |
| `Concurrent`, `StrictConcurrent` | One call compared with two calls released together, without crash injection | `TestConcurrentFailures`, `TestRendezvousDoubleReceipt` |
| `Job`, `StrictJob` | Dispatch and retry through Laravel's queue worker | `TestJobKeyPolicy`, `TestNormalPartialDelivery`, `TestStrictLaravel` |
| `Workflow`, `StrictWorkflow` | Recover through the workflow engine, including work done before step completion | `TestStrictWorkflowPersistsPayment`, `TestKilledWorker` |

A failed baseline stops the comparison. If setup fails, work ends in an error
or a state assertion fails, both modes report a test failure. Successful
replays compare net effects since setup with those of the baseline.

- **Normal** fails on extra effects, except those explicitly allowed. A lost
  effect alone can pass. For a job that cannot retry, onceproof logs the
  reason and runs neither the job nor its final assertions.
- **Strict** also fails on fewer occurrences of any positive baseline effect,
  undeclared reliance on repeated HTTP keys, a job that cannot retry or a
  skipped required replay. Neither mode can infer what the baseline itself
  omitted. Use `Check` for that.

Run the full parent test. A filter or `t.Skip` can omit a comparison in normal
mode. Strict checks require the baseline and all scheduled replays once the
parent runs. Verify that the parent itself was selected. Use Go's test
result for automation. Subtest names, response numbers, report ordering and
diagnostic prose can change. Assert the failing scenario and cause in regression
tests. A build failure, timeout or panic is never evidence of a duplicate.

## Who owns the fixture

- onceproof creates a fresh `*Run` or `*App` for each baseline and replay.
  Capture it in that run's handlers and callbacks. Create mutable fixtures in
  setup and keep durable state across attempts within a replay. Release resources
  with the subtest's cleanup. Keep independent observations for later assertions.
- Configure `Run.Responses` and inject `Run.Client`. On Laravel, pass the client
  options through to `laraveltest.New`, use `RefreshDatabase` with a database
  and configure `App.HTTP` and `App.Mail`. Zero values lack the recorder or
  application. Copying a live fixture shares mutable state, and `App` contains
  a lock. Use the supplied pointers within the run. Manual construction, live
  copies, use after cleanup and replacing the recording transport are
  outside the supported lifecycle.
- Register policies, allowances and callbacks in setup. Return a handler, job
  or workflow. Join background work before returning. In the concurrent pair,
  both workers call the same handler. Synchronize shared state and response
  fakes, and return errors from workers. Pass each handler's context to
  `Rendezvous` to align the two calls. In a single delivery it returns nil.
  In a pair, propagate its error if canceled or the peer exits early. Never
  hold a lock the peer needs. Check final state once both workers finish.

## What counts as one effect

**Within a run**, deduplication affects counts. The fake still handles
repeated requests. Empty methods, GET, HEAD and OPTIONS don't count as writes.
A single nonblank `Idempotency-Key` groups writes by method, full target and
key. The target includes the query and excludes the fragment. Leading and
trailing spaces and tabs around the key are ignored. Multiple values provide
no protection. Unkeyed PUT and DELETE requests with the same method, target
and body count once. If your provider applies those writes more than once,
use an independent ledger check.

Normal mode assumes a provider honors repeated keys and logs that assumption.
`TrustKeys` makes it explicit. Only trust a provider for its guaranteed
retention window. `IgnoreKeys` uses the unkeyed rules. Match the host
case-insensitively, including the port. Don't declare both for one host.
Strict mode and `CheckKeys` reject changed body bytes on keyed retries.
Neither verifies the real provider. See `TestRunKeyPolicy` and `TestJobKeyPolicy`.

**Across runs**, HTTP counts use the report name. For example,
`POST https://cache.test/sites/42/purge?region=west` becomes
`POST https://cache.test/sites/{id}/purge`. The name drops the query and
fragment and replaces numeric, UUID and ULID path segments with `{id}`.
For extra effects, unmatched paths can be grouped by method, scheme and host
under `/...`. Strict missing-effect checks use the original normalized names.
`Allow` accepts extra occurrences by report name, including any resources
sharing that name. It cannot waive missing work, key policy or state failures.
Even strict mode can pass when a replay writes once to site 43 instead of
site 42. The names and counts still match. Assert the intended target with
`Check` or compare the fake's ledger with `Snapshot`. See
`TestAllowedInvalidation`.

Laravel counts sent and queued mail by mailable name. Normal mode groups by
nonempty email ID across both. Strict mode counts each attempt unless
`TrustEmailIDs` is declared. Give each message a distinct ID across message
types and recipients. The same ID cannot prove equivalent content.
See `TestStrictEmailIDsAcrossSentAndQueuedReceipts`.

## State and failure boundaries

- `Count` reads cumulative totals before and after work and can also run between
  workflow steps. Supply a side-effect-free callback and a unique nonblank
  name. A nil callback, blank name or duplicate fails setup. A collision with
  an observed automatic effect fails when counting. See `TestCountRegistration`
  in both modules.
- Laravel compares row counts by table name in the default database. Updates
  and compensating writes can leave those unchanged. `Snapshot` compares
  selected final string values and names across runs. An empty name, missing reader,
  duplicate name or read error fails. Differences identify the name without
  printing the values. `Check` runs each registered application assertion on
  successful work, including the baseline, before cleanup. Checks with the
  same label all run. Keep callbacks read-only and independent of the order
  of checks relative to snapshots. Keep secrets out of callback errors and
  labels. See `TestCheckBalance` and `TestCheckIncompleteOrder`.
- `LoseResponse` drops the first matching successful write reply after setup
  in each Go run, including the baseline. The fake has processed the request.
  The caller gets an error matching `context.DeadlineExceeded` and that reply
  has no crash point. A run with no matching 2xx response fails. Assert the provider ledger independently to catch
  duplicates already present on the baseline. See `TestLostReplyInlineRetry`.
- A simulated panic runs deferred cleanup. An OS kill can leave different
  persisted state. Arbitrary gaps between writes and unobserved SDK calls are
  outside the simulation. In crash tests, an HTTP write on a goroutine started by
  the handler can be counted but cannot be interrupted safely. Normal mode
  skips that replay and strict mode fails. A pass covers only the paths and
  schedules exercised.

### Named boundaries on main

`Run.Boundary` is available on main only for plain Go. Core v0.2.2 and
v1.0.0-rc.1 remain unchanged. Register one hook per operation on the
`Func` or `StrictFunc` setup goroutine. Recreate it in every setup.
Use a short, nonsecret name matching `[a-zA-Z0-9][a-zA-Z0-9_-]*`. Call the
hook directly on the handler goroutine after a fake accepts an operation or a
wrapper successfully commits, before acknowledging it. An error or cancellation
before acceptance should return without calling it. Cancellation after acceptance
doesn't undo a commit. Keep the hook at the point of acceptance.

Keep hooks local to their fixture. Passing hooks between live fixtures or
running them during cleanup is unsupported. A stale hook fails its parent
test while that test is active. Using a nil or zero `Run` or invoking a
hook after the parent test ends panics. See `TestBoundaryLifetime`.

Each call in the normal delivery schedules a fresh replay, numbered per name.
Only the selected occurrence interrupts the first delivery. The retry runs
without another interruption. HTTP response numbers are independent.
Both modes reject duplicate, invalid, late and unobserved baseline registrations,
wrong-goroutine calls, swallowed crashes and unreachable targets. Concurrent
tests reject registration. Strict runs also require the same named registrations
and sequence up to interruption, and fail on a filtered replay. There is no
combined ordering check across HTTP and named calls.

During panic unwinding, a deferred cleanup can replace a simulated crash with
its own panic. The core now propagates that failure for both HTTP and named
interruptions. See `TestBoundaryDoesNotHideCleanupFailure`.

The hook adds no effect or deduplication policy. A strict run with a boundary
and no counts, delivery HTTP writes, checks or snapshots fails. An HTTP
request used only to seed the fixture does not qualify. An unrelated count can
still miss the duplicate. Assert accepted work and final state independently,
as in the [broker example](examples/outbox).
The hook cannot intercept arbitrary code, model background commits, or deliver a
broker error. The existing fixture lifetime applies. See
`TestBoundaryReplaysEachOccurrenceAlongsideHTTP`, `TestBoundaryDiagnostics`
and the core Unix `TestKilledWorker`.

## Experimental test attributes on main

[The v1 event format](docs/events.md) is opt-in. Its version identifies
the schema independently of module tags. Use the terminal Go events for
verdicts. Human-readable text and generated child names remain diagnostic.
Test fixtures can emit attributes too, so consume only trusted project output.

The [optional command](docs/cli.md) checks one parent in the current
package. Its flags, summary and exit codes are experimental. It runs
separately from the library. Applications need no command dependency.

## Version boundaries

The adapter stays pre-v1. It shares core internals and retains the embedded
`*laraveltest.Client`. Both explicit client access and promoted methods such
as `app.Context()` remain available. The promoted API follows the selected
Laravel Go version. The integration baseline is Laravel Go v0.5.0. The
[latest-framework workflow](.github/workflows/latest-laravel.yml) looks for
regressions on newer releases. Verify the version selected by your own
application with `go list -m go.laravel.com` and run its tests before upgrading.

Run `bash tools/check-api.sh` with a patched Go 1.27 toolchain. It compares
the public packages of each module with its own published baseline, using a
pinned version of Go's apidiff. Update each baseline after verifying its
published tag. Review additive changes too, especially promoted framework
methods and exported fields. A signature comparison cannot catch changes in
provider policy, replay order or diagnostics. Rerun the behavioral tests above
and the [published consumer checks](examples/check-release.sh). Any change to
the defaults, supported fixture lifecycle or embedded client needs an explicit
compatibility decision and migration notes.

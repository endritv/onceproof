# Retry checks for Go and Laravel Go

## Evidence and acceptance criteria

The baseline used the published v0.1.0 modules in a separate Go 1.27.5
consumer with `GOWORK=off`, no replacements and `go.laravel.com v0.5.0`.
The starting commit is `74986c5`. All consumer requests used the library
fakes. The queue and workflow used SQLite in memory. The network syscall trace for the test binary was empty.

| Case | v0.1.0 observation | Expected after the change |
| --- | --- | --- |
| Whitespace-only key on a POST | Handler, job and workflow passed | All report 1 expected, 2 observed |
| Same key with different outer spaces or tabs | Handler reported 2 | Pass for 1 effective request |
| Stable key in a lowercase Go header map entry | Handler reported 2 | Pass |
| Same key and target, changing URL fragment | Handler and job reported 2 | Pass |
| Go request with empty Method | Handler reported a duplicate | Treat as GET |
| Allowed retry-only webhook | Handler reported 0 vs 1 for a host wildcard | Honor the exact Allow without silencing other paths |
| Custom Count with the same name as an automatic charge | Handler and workflow passed despite two unkeyed charges | Explain the conflict and fail |
| A PUT body equals the next request’s key, but its payload changes | Handler passed | Count both writes |
| Select a crash subtest without its baseline | Nil pointer panic in Worker.Turns | Explain how to run the parent test without panicking |

Controls for all three APIs passed with a stable key and failed with an
unkeyed charge. Keep these controls. Match specific failure messages so a
compilation error, panic or skipped test cannot satisfy a negative test.

## Implementation order

1. Match HTTP behavior in both adapters. Trim HTTP space and tab, recognize
   header names case-insensitively, drop fragments from target identity and
   handle Go's implicit GET. Preserve path and query distinctions. Test that a
   PUT or DELETE body cannot collide with a key of the same text.
2. Protect automatic effects from custom counter collisions. Apply exact
   allowances before grouping changed URLs. Preserve generated-ID and seeded
   slug handling. Explain how to name custom counts.
3. Guard missing baseline and filtered response subtests. Never present an
   unexecuted crash point as a verified replay. Preserve unfiltered replay and
   worker recovery semantics.
4. Add a runnable retryable Laravel job beside the handler and checkout.
   Reduce stack noise for the queue's simulated crash only. Preserve ordinary
   application errors, warnings and custom logging behavior.
5. Show attempts and effective requests in verbose runs when deduplication
   occurs. Avoid printing keys, query strings and payloads. Document the
   provider assumption, concurrent work, custom SDKs, and database limits.
   Ship a repeatable public-API comparison against the published release.

## Reproducing the results

Run these from the repository root on Linux with Go 1.27.1+, Bash and strace.
The first command downloads the published dependencies into the configured
Go cache. The second uses the local modules from this checkout.

```bash
bash examples/check-retries.sh v0.1.0
bash examples/check-retries.sh local
```

The [consumer tests](examples/testdata/retries/edge_test.go) exercise only
public APIs. The script exits successfully when all 19 observations match the
selected version. In particular, a pass on the blank-key case reproduces the
bug in v0.1.0. The local version must report the duplicate. Six control cases
keep the same result across versions. The filtered test checks for the known
panic on v0.1.0 and an explicit skip on the branch.

## Validation and delivery

Run the same consumer against the branch. Run race tests and coverage for core
and Laravel, including the existing killed-worker tests. Run vet, formatting,
module tidiness and lint checks for the three modules. Check the safe examples
and the intentionally broken checkout, including the email and charge counts.
Use only fakes for outside services. Record any untested platforms or databases.

Both Go modules share internal code. Pin the Laravel adapter to the core
commit so installing the adapter alone works from the review branch. When
releasing, tag the core first and update the adapter's core requirement to
that release before tagging the adapter.

## Additional checks for application contracts

Three further experiments passed on v0.1.0 despite a changed payload, two
writes to a fake provider that ignored the key, and a balance falling from
100 to 80 instead of 90. These illustrate the default model's limits. Keep
the existing default and make stricter checks opt-in.

- Add `CheckKeys()` to Run and App. Reject a different byte sequence for the
  same method, target and key within one run. Do not print the key or bodies.
  `IgnoreKeys(host)` models a provider that ignores keys. Test both APIs with
  changed and identical payloads, and verify that another host is unaffected.
- Add `Check(name, func() error)` to both adapters. Run assertions after the
  normal run and each successful replay. Check an account update and a partial
  write, including after the worker misses a successful response.
- Add `onceproof.Concurrent` for a handler with shared, thread-safe state.
  Compare two simultaneous deliveries with a single delivery. Test a duplicate,
  a guarded write and a stable key under the race detector. Leave database
  concurrency to isolated multi-connection integration tests.
- On an adapter release tag, run a clean consumer against both matching
  published modules. Verify the two versions, the safe handler, workflow and
  job, and the failing checkout. A checkout with local replacements should
  never count as a successful release check.

Provider-specific key expiration and adapters for gRPC or a particular SDK
need concrete service contracts and demand. In the meantime use Count for
external effects and Check for application invariants.

## Validation results at 35c8647

Linux amd64, Go 1.27.5 and SQLite were used for the 19 consumer checks.
All observations matched the expected outcomes for both versions. The branch corrected six false-negative cases and six
false-positive cases. The remaining observations were six controls and the
filtered-run panic, now a skip. Case counts include the same bug exercised through multiple adapters.

Race tests covered 91.8% of core statements and 87.8% of adapter statements.
The safe examples passed under the race detector. The broken checkout exposed
both duplicate effects. Formatting, vet, module tidiness and golangci-lint
v2.14.0 passed. The release script also passed locally against v0.1.0.
GitHub-hosted execution, macOS, MySQL and PostgreSQL remain unverified here.

To exercise the extra checks and the release script, run the following
commands from the repository root.

```bash
go test -race -count=1 ./...
(cd laravelgo && go test -race -count=1 ./...)
(cd examples && go test -race -count=1 ./handler ./fixed ./job)
bash examples/check-release.sh v0.1.0
```

The queue stack filter matches Laravel Go v0.5.0's simulated retry warning.
A changed warning format may restore the verbose stack. A regression test
checks this behavior. Concurrent releases two handlers together and cannot
guarantee a specific schedule. A lost response is modeled by stopping the
worker before it acts on the response. The test never opens a payment socket.

## Second iteration from 35c8647

The branch already checks changed key payloads on request, lets a host ignore
keys, runs final assertions, compares concurrent deliveries, logs attempt
counts, and includes a job example and release consumer CI. Keep those APIs.

A baseline probe passed with a missing SDK receipt and a balance of 80 instead
of 90. A Laravel job also passed when the first attempt charged the customer
and the second skipped the receipt. Neither probe opened a network socket.

1. Add strict entry points for functions, concurrent deliveries, jobs and
   workflows. Require a host policy before trusting keys, check payloads,
   compare effects in both directions and fail on missing replay coverage.
   Preserve existing calls and explain unconfirmed key assumptions in verbose
   logs. Exercise stable and unsafe controls and deliberate Allow exceptions.
2. Compare named final-state snapshots against the baseline without printing
   their values. Exercise a persisted partial write, an update and an SDK
   effect. Keep Check for application-specific predicates.
3. Simulate a timeout after a fake successful write so application retry code
   runs. Show lost acknowledgements in both clients. Coordinate two Go workers
   at a chosen point without sleeps and fail cleanly if a participant exits.
4. Run public consumer examples, full race suites, vet, lint and tidy. Pin the
   adapter to a verified core commit. Keep gRPC transport support deferred
   until a concrete service needs it. Use a fake client, Count and snapshots
   for SDK behavior without pulling new dependencies into the core.

### Reproduce the strict checks

For a standalone consumer of this iteration, install the adapter revision
below. Its module file pins core to `96b9c5a27a19`. A plain Go project can
install that core revision alone. These revisions are newer than v0.1.0.

```bash
go get github.com/endritv/onceproof/laravelgo@1565229ee192
```

These commands intentionally fail on the unsafe handlers. Run from the
repository root with Go 1.27.1 or newer. Drop the environment settings to
run the regression tests that verify each diagnostic and its safe control.

```bash
ONCEPROOF_STRICT=lost go test -count=1 -v -run '^TestStrictDeliveries$' .
ONCEPROOF_STRICT=unknown go test -count=1 -v -run '^TestStrictDeliveries$' .
GOMAXPROCS=1 ONCEPROOF_DOUBLE_RECEIPT=1 go test -count=1 -v -run '^TestRendezvousDoubleReceipt$' .
(cd laravelgo && ONCEPROOF_STRICT_LARAVEL='job partial' go test -count=1 -v -run '^TestStrictLaravel$' .)
(cd laravelgo && ONCEPROOF_STRICT_LARAVEL='workflow partial' go test -count=1 -v -run '^TestStrictLaravel$' .)
```

| Scenario | Expected diagnostic or control |
| --- | --- |
| Go saves “started”, then loses the payment response | Missing SDK receipt (1 expected, 0 observed) and a different balance snapshot |
| Undeclared payment provider | Declare `TrustKeys` or `IgnoreKeys` before relying on a repeated key |
| Two workers read an unclaimed receipt | Two receipts even on one CPU. The atomic claim in the overlap example sends one |
| A Laravel job or workflow treats “started” as complete | Missing receipt POST and a different payment status. Resuming the operation leaves the row paid |
| Connection fails on a write before a read | Zero delivered write responses. With a successful HTTP retry, exactly one response is eligible for a crash |
| Lost reply, successful retry, worker killed, job retried | Three requests and one keyed charge in both the simulation and a separate SQLite worker killed by SIGKILL |

Run the passing examples and the process comparison separately.

```bash
(cd examples && go test -race -count=1 ./handler ./fixed ./job ./overlap ./timeout ./state)
(cd laravelgo && go test -count=1 -v -run 'TestKilledWorker/job:_lost_reply|TestRetryLostReplyBeforeCrash' .)
```

### Second iteration results and limits

Go 1.27.5 on Linux amd64 with Laravel Go 0.5.0 and SQLite passed the race
suites with 90.3% core and 87.7% adapter statement coverage. All six safe
examples passed. The broken checkout still reported two charges and two
emails. All 19 earlier consumer observations matched the checkout's expected
results. Formatting, vet, lint, module tidiness and workflow syntax passed.

The unsafe receipt check passed 100 times on one CPU using the start gate
alone. With a rendezvous after both reads it exposed the duplicate in all
100 runs. In both timeout examples, removing the key produced two fake
debits even in the normal run. Restoring the key produced one. The consumer
probes ran with network sockets blocked. The killed-worker test used only
a local test server.

Keep application invariants for errors shared by every run. Snapshot only
stable values. A captured HTTP request cannot verify remote key retention,
and a rendezvous covers only the selected schedule. The next candidate for
a separate adapter is a unary RPC client with a concrete retry contract.
Require a fake server test for response loss and request identity before
adding a transport dependency. Streaming retries, arbitrary database
instruction boundaries and multi-connection contention remain outside
these tests. macOS, PostgreSQL, MySQL and hosted CI were not exercised here.

## Statement coverage audit from c5783b6

The baseline and final profiles use the repository's race and coverage
flags on Linux amd64, Go 1.27.5, Laravel Go 0.5.0 and SQLite. The table
counts each source block once across the test binaries in its module.

| Package | Before | After |
| --- | ---: | ---: |
| onceproof | 177/196 | 196/196 |
| internal/crash | 100/119 | 119/119 |
| internal/effects | 162/171 | 171/171 |
| laravelgo | 243/277 | 282/282 |

All 66 core functions and 47 Laravel functions had full statement
coverage. The extra five Laravel statements come from separating queue
preparation and the retry loop. Public entry points and CI thresholds
are unchanged. Full statement coverage leaves other schedules, combinations
of branches and provider behavior to verify separately.

### Where the gaps were

Some tests intentionally fail in a child process. The original parent
profile missed those counters. The test harness now passes the Go tool's
coverage directory to the same instrumented executable. Go combines the
counters. The tests still verify failure messages and exit outcomes.
The following counts refer to the original profile, before forwarding.

| Source file | Missed | Behavior verified |
| --- | ---: | --- |
| `concurrent.go` | 9 | Skipped, failed or unreadable baseline, missing pair, worker error, double debit and receipt |
| `onceproof.go` | 7 | Empty setup, handler failure before or after crash, swallowed panic, duplicate and final check diagnostics |
| `recorder.go`, `rendezvous.go`, `timeout.go` | 3 | Truncated upload closes without a charge, cancellation while blocked, unused lost reply |
| `internal/crash/check.go` | 15 | First report for each duplicate, cleanup order, invalid baseline, skipped or unreachable responses and asynchronous delivery |
| `internal/crash/crash.go` | 4 | Replacement after a step crash and recovery that swallows the simulated crash |
| `internal/effects/checks.go`, `count.go`, `effects.go` | 5 | All failed checks in order, nil callback, hostless request, unrelated or empty headers |
| `internal/effects/state.go` | 4 | Snapshot registration drift in either direction, changed private values and missing positive counts |
| `laravelgo/effects.go` | 5 | Provider conflict, busy cursor, schema rename during counting and preservation of the last good snapshot |
| `laravelgo/job.go` | 10 | Default options, invalid invoice, worker lookup, failed acknowledgement, recovered crash and reservation lifecycle |
| `laravelgo/laravelgo.go` | 12 | Client configuration, nil job, one try, assertion failures, key and mail policies, duplicate reporting |
| `laravelgo/workflow.go` | 7 | Invalid name, count conflicts before and during a step, failed reads after commit, swallowed crash and retrying an approval |

Laravel validates the default connection during startup. The missing
connection test calls the private preparation helper with an unconfigured
name, then verifies that a valid dispatch can still take the unique lock.
The acknowledgement test runs Laravel's worker with a reservation that
fails just its delete operation after one fake charge.

Run both commands below in the root module and again in `laravelgo`.
The first measures each package independently. The second also counts
calls made by other packages in the same module. Inspect both profiles
with `go tool cover -func`.

```sh
go test -race -count=1 -shuffle=438012 -coverprofile=package.out ./...
go test -race -count=1 -shuffle=968517 -coverpkg=./... -coverprofile=cover.out ./...
go tool cover -func=package.out
go tool cover -func=cover.out
```

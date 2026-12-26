# Retry checks for Go and Laravel Go

## Evidence and acceptance criteria

The baseline used the published v0.1.0 modules in a separate Go 1.27.5
consumer with `GOWORK=off`, no replacements and `go.laravel.com v0.5.0`.
The starting commit is `74986c5`. All requests used the library fakes. The queue and workflow used
SQLite in memory. The network syscall trace for the test binary was empty.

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

Run these from the repository root on Linux with Go 1.27+, Bash and strace.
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

## Follow-up experiments

Measure concurrent delivery with an explicit scheduler, track database updates
with application-specific counters, and explore provider-specific key scope
and expiration. These need separate contracts. The current model compares
observable effects of a single replay and assumes the provider honors keys.

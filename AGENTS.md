# Testing onceproof

- Arrange a fresh fixture for each run, exercise the behavior, then assert the outcome. Use names and whitespace to separate the three phases.
- Explain non-obvious failure modes, concurrency assumptions and why a fake behaves as it does. Remove comments that just restate the code. Keep useful rationale and build directives.
- Prefer the real Go handler or Laravel queue, workflow and SQLite integration. Use local fakes at service boundaries. Verify requests, side effects, errors, final state and cleanup as appropriate. Never contact a live provider.
- Pair unsafe scenarios with safe controls. For an expected failure, verify the failing subtest and its diagnostic. Synchronize concurrent tests with explicit events or `testing/synctest`, never sleeps.
- Follow [CONTRIBUTING.md](CONTRIBUTING.md) for crash simulation and regression checks. Keep subprocess diagnostics and coverage from the same instrumented test binary. Do not exclude code or weaken assertions to raise coverage.

Run the following in both the root and `laravelgo` modules. Check the profile for uncovered statements as well as the total.

```sh
go test -race -count=1 -coverpkg=./... -coverprofile=cover.out ./...
go tool cover -func=cover.out
go vet ./...
golangci-lint run
go mod tidy -diff
```

Run the safe examples and the intentionally failing checkout separately as described in the [README](README.md).

## Merged branches

Use pull requests for changes to `main`. After a merge, verify the source
branch tip is an ancestor of `main` and no open PR uses it as head or base.
Then delete the merged source branch. Preserve `main`, tags and unrelated
branches. Leave a branch in place if its tip has changed since verification.

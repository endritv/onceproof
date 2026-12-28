# Working on onceproof

## Scope and decisions

- Start with the request, the working tree and the affected entry point.
  Trace the call through the implementation, tests and diagnostics before
  editing. Reproduce a bug with a failing case and a safe control. Use the
  existing code path that owns the behavior. A finding can be enough.
- For material changes, state the files, scope, verification and risks up
  front. Resolve ambiguous behavior, public API, security or release decisions
  with the owner. Ask again only when the agreed plan materially changes.
- Keep the goal, approved scope, decisions, blockers, exact reproduction and
  verification results together when handing work off. Report the change,
  evidence and unverified parts briefly. Omit filler and generated footers.

## Modules and design

- Root is dependency-free Go 1.25+ core. `internal/` is shared implementation.
  `laravelgo/` is a separately tagged adapter for Go 1.27+ with Laravel Go
  v0.5.0 as its baseline. `examples/` and `tools/` are separate Go 1.27+
  modules. Keep developer dependencies in `tools/`. Use supported Go patches
  for development and verify minimum compilers separately.
- Preserve public signatures and behavior, including normal and strict
  defaults. See [CONTRACT.md](CONTRACT.md). Keep changes focused and
  functions cohesive. Add interfaces or helpers only for a demonstrated need.
- Use idiomatic names and gofmt. Handle errors explicitly. Wrap with context
  when useful and preserve error identity where callers depend on it.
  Propagate cancellation, synchronize shared state and bound worker lifetimes.
- Treat complexity and duplication warnings as design feedback. Never add
  blanket lint suppressions. Scope necessary exceptions to one rule and
  explain why it does not apply.

## Tests and comments

- Arrange a fresh fixture per run, exercise the behavior, then assert the
  outcome. Use names and whitespace for those phases. Keep durable state
  across attempts within one replay.
- Prefer real handlers, Laravel queues, workflows and isolated databases.
  Use local fakes at service boundaries. Never use live providers, customer
  data or a shared database. Verify requests, effects, errors, state and cleanup.
- Follow [CONTRIBUTING.md](CONTRIBUTING.md). Pair unsafe cases with safe
  controls. For reporting changes, include a false-alarm control. For crash
  simulation changes, extend `TestKilledWorker`. Assert the failing subtest
  and its specific diagnostic. A build failure, panic, skip or timeout
  cannot demonstrate duplicate detection.
- Use events or `testing/synctest` for concurrency, never sleeps. Keep child
  diagnostics and coverage from the same instrumented test binary. Preserve
  full statement coverage without exclusions or weakened assertions.
- Preserve exported GoDoc, build directives and comments explaining
  invariants, failure modes, security, concurrency or fake behavior. Remove
  narration of obvious code. Keep comment cleanup free of behavior changes.

## Local checks

Run `tools/check.sh -h` for the available checks. The script uses the
installed toolchain, cached modules and isolated local fixtures. If the
cache is cold, use `go mod download` in each module and run
`bash tools/check-api.sh` with module downloads enabled. Use CI's
golangci-lint version for full checks.

```sh
tools/check.sh core TestCountRegistration
tools/check.sh laravelgo TestCheckBalance
tools/check.sh examples
tools/check.sh all
```

`all` checks formatting, tidy diffs, race tests and coverage for both
libraries, vet, lint, the safe and intentionally broken examples and API
compatibility. Hosted CI also checks the compiler and platform matrix,
MySQL, PostgreSQL and vulnerabilities. Report any checks you could not run.

## Pull requests and releases

- Use one goal per PR against protected `main`. Wait for required reviews
  and checks. Never bypass protection or push directly to `main`.
- After merging, verify automatic branch deletion. If a source branch
  remains, delete it only when its tip still equals the merged head, is an
  ancestor of `main` and no open PR uses it as head or base. Preserve
  `main`, tags and unrelated branches.
- Release only approved versions from verified green commits. For paired
  releases, publish the core tag first, then pin that published version in
  the adapter via PR. Check the candidate without local replacements before
  tagging `laravelgo/vX.Y.Z`. Never move a tag. Verify adapter-only resolution
  and both modules with [the consumer check](examples/check-release.sh).
  Keep the changelog, README and [skill](skills/onceproof/SKILL.md) in sync.

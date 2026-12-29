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

- The dependency-free core requires Go 1.25+. `internal/` is shared.
  The separately tagged `laravelgo/` module targets Laravel Go v0.5.0.
  The adapter and `examples/` require Go 1.27.1+ on main. The published
  adapter v0.2.2 declares Go 1.27. Keep developer dependencies in `tools/`
  (Go 1.27+). Use supported patches and verify minimum compilers separately.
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
  outcome. Use names and blank lines to make Arrange, Act and Assert clear.
  Skip boilerplate labels. Keep durable state across attempts within one replay.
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
- Comment only when the reason would be hard to infer. Explain why an
  invariant, ordering, failure mode or security constraint matters.
  Skip what the code already says. Keep comments short and conversational.
  A function or test name is often enough.
- Use the exact Humanize skill for new or reworded Go comments. If it is
  unavailable, say so and limit cleanup to deleting redundant text.
  Preserve public GoDoc contracts, examples, licenses, directives and
  useful rationale. Keep comment cleanup free of behavior changes.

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
libraries, vet, lint, the safe examples, expected checkout and outbox
failures and API compatibility. Hosted CI also checks the compiler and
platform matrix, MySQL, PostgreSQL and vulnerabilities. Report any checks
you could not run.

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

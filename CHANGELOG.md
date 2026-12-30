# Changelog

This project follows [Semantic Versioning](https://semver.org). Before 1.0, a
minor version may change the API.

## Unreleased

- Require Go 1.27.1 for the Laravel Go adapter and integrated examples to
  avoid a [`database/sql` deadlock](https://github.com/golang/go/issues/81151)
  in Go 1.27.0. The published adapter v0.2.2 declares Go 1.27. The core
  module's minimum stays at Go 1.25.
- The development adapter pins core commit `e5f7b415f8c3` for the shared
  test harness, request diagnostics and retry attributes. Pin a matching
  published core before releasing the adapter.

## 1.0.0-rc.2 (core prerelease)

- Use [`Run.Boundary`](examples/outbox) in a fake to replay the gap between
  a successful write and the worker recording it.
- HTTP repeat reports distinguish missing keys, changed keys and providers
  configured with `IgnoreKeys`.
- Set `ONCEPROOF_EVENTS=v1` for [Go test attributes](docs/events.md).
  The optional [CLI](docs/cli.md) checks that a test ran its planned replays.
  Both the attributes and the command are experimental.
- The core and CLI require Go 1.25+. The adapter remains at v0.2.2.

## 0.2.2 (2026-12-28)

- Core now fails test setup when `Run.Count` receives a duplicate name,
  a blank name or a nil callback. Previously a second registration could
  silently hide a duplicate effect and a nil callback could panic. Register
  each counter once on the setup goroutine.
- The Laravel Go adapter applies the same checks to `App.Count` for queued
  jobs and workflows. It moves from v0.2.0 to v0.2.2 to match the fixed
  core dependency. Its Go and Laravel Go minimums are unchanged.

## 0.2.1 (2026-12-27)

- Lower the minimum Go version for the core module to 1.25. The Laravel Go
  adapter stays at v0.2.0 and still requires Go 1.27, as do the examples.
- Add a [retry testing skill](skills/onceproof/SKILL.md) for Codex and
  Claude Code, with runnable Go, queued job and workflow tests.

## 0.2.0 (2026-12-27)

- Add `StrictFunc`, `StrictConcurrent`, `StrictJob` and `StrictWorkflow` to
  detect missing effects, skipped replays and undeclared key assumptions.
  Declare provider guarantees with `TrustKeys` and Laravel's `TrustEmailIDs`.
  Verbose tests explain when a repeated HTTP write relies on an implicit key policy.
- Compare selected final state with `Snapshot`. Add `Run.LoseResponse` to
  simulate a timeout after a fake payment succeeds and `onceproof.Rendezvous`
  to coordinate two Go deliveries at a chosen point.
- Keep failed Laravel writes from taking a later response's crash point.
  Add examples for lost replies, SDK effects and partially saved orders.
- Add `CheckKeys`, `IgnoreKeys` and final-state `Check` to both Go and Laravel
  tests, and `onceproof.Concurrent` for two deliveries of a Go handler.
- Match blank, padded and differently cased HTTP headers, fragments and
  implicit GET requests to HTTP behavior. Keep keys separate from PUT and
  DELETE bodies.
- Reject custom counts that would hide automatic effects. Respect exact
  allowances for retry-only requests.
- Explain incomplete filtered replays and fail them in strict mode. Report
  HTTP attempts and deduplicated totals and omit the simulated queue panic stack.
- Add a queued job example, a regression script and a published-module
  consumer check for paired release tags.
- Prepare the queue worker before dispatch and use the same test schema
  for Laravel database clients on SQLite, PostgreSQL and MySQL.

## 0.1.0 (2026-12-26)

First release.

- `onceproof.Func` tests any Go function that runs again after a crash, such as
  a message handler.
- `laravelgo.Workflow` tests Laravel Go workflows, and `laravelgo.Job` queued
  jobs.
- Both crash after the work and after each response, and report repeated
  requests, emails, database rows and anything added with `Count`.

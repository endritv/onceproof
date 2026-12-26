# Changelog

This project follows [Semantic Versioning](https://semver.org). Before 1.0, a
minor version may change the API.

## 0.1.0 (2026-12-26)

First release.

- `onceproof.Func` tests any Go function that runs again after a crash, such as
  a message handler.
- `laravelgo.Workflow` tests Laravel Go workflows, and `laravelgo.Job` queued
  jobs.
- Both crash after the work and after each response, and report repeated
  requests, emails, database rows and anything added with `Count`.

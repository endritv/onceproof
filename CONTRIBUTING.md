# Contributing

Bug reports and small fixes are welcome. Please open an issue before a larger
change, so we can agree on it first.

The core, `laravelgo` and `examples` are separate Go modules. The `tools`
module pins the API comparison tool. See [the retry contract](CONTRACT.md)
for the regression matrix and compatibility checks. Run these checks in
the module you changed.

```bash
go test -race ./...
go vet ./...
golangci-lint run
```

The Laravel tests use SQLite in memory. Set `ONCEPROOF_DATABASE` to run them on
another database:

```bash
ONCEPROOF_DATABASE='postgres://postgres@127.0.0.1/onceproof?sslmode=disable' go test ./...
```

`examples/broken` fails on purpose.

A change to what gets reported needs three tests: one unsafe case that is
caught, one safe case that passes, and one that must not raise a false alarm.
If it changes how a crash is simulated, add a case to `TestKilledWorker`, which
compares the simulation with a worker that is really killed.

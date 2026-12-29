# Did the right customer get billed?

A retry can leave three paid reports and still bill the wrong customer.
Use `Check` when you know the expected result. It runs on the baseline too,
so a consistently wrong first run fails. [The checkout examples](state_test.go)
also use `Snapshot` to detect differences from that first run.

Run from the repository root with Go 1.27.1 or newer. The first command
should pass. The second turns on both bugs and should exit 1.

```sh
go -C examples test -race -count=1 -v ./state
ONCEPROOF_STATE_UNSAFE=1 go -C examples test -race -count=1 -v ./state
```

## Plain Go · check the provider's ledger

In [TestBilledReports](reports_test.go), the fake bills once per report key
and account. If the worker stops before recording the first reply, it
retries report a and processes c before b. Sorting a copy of the ledger
by report ID lets that safe reorder pass.

The bug assigns the in-flight account to every pending report. Both accounts
share the HTTP label `POST https://reports.test/accounts/{id}/reports`.
The provider still bills exactly three reports. Comparing the pairs catches
the mistake in `crash_after_response_1` and `crash_after_response_2`.

```text
Check("billed reports"): got [{a 42} {b 42} {c 42}], want [{a 42} {b 42} {c 99}]
```

The IDs here are synthetic. Keep customer details out of real test failures.
To try just this example with Go 1.25+, run the file from the repository root.

```sh
go test -mod=readonly -count=1 -race -v examples/state/reports_test.go
```

## Laravel Go · read the saved points

In [TestInvoicePoints](points_test.go), invoice 42 earns 49 points. The
workflow can stop after updating the SQLite row and before Laravel saves
the step. Setting the invoice's points to 49 is safe to repeat. Adding 49
on each attempt leaves the row count unchanged, but `crash_after_reward`
fails when the check reads the row.

```text
Check("invoice 42"): got 98 reward points, want 49
```

To replay one example, add `-run '^TestInvoicePoints$'` before `./state`.
Run the whole parent so strict mode can compare the baseline and retries.

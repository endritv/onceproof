# What changes when the worker adds a write?

[The worker](worker.go) charges an order and sends a receipt. Both tests
use the same [fake provider and saved order stage](fixture_test.go). The
fake checks the host, method and order ID. It commits once per endpoint
and nonempty key. The final assertion requires one effect per operation
and a completed order.

Run the safe version from the repository root with Go 1.27.1 or newer.

```sh
go -C examples test -race -count=1 -v ./replay
```

The [table-driven test](manual_test.go) interrupts the worker after a
chosen response using a local HTTP transport. [StrictFunc](onceproof_test.go)
finds those responses during the normal run. Both simulate interruptions
in process. The fake and the saved stage survive a retry within each test.

## Change the worker in a temporary copy

On Linux with Bash, Go 1.25+, a C compiler and strace with syscall injection,
run the following from the repository root.

```sh
bash examples/replay/verify.sh
```

The script downloads the published core v1.0.0-rc.1 in a fresh module.
It blocks socket creation in the race-enabled test binaries, checks the
expected failures and discards the copy. Look for the final line confirming
that all expected outcomes matched.

| Change | Explicit table | StrictFunc |
|---|---|---|
| Stable keys | Four cases pass | Four cases pass |
| Remove either key | Catches the corresponding duplicate | Catches the same duplicate |
| Treat a started charge as complete | Catches a missing receipt | Catches a missing receipt |
| Add an unkeyed shipment and require one shipment in the shared ledger | The original four cases pass | The new fifth case catches two shipments |
| Add the missing table row | Catches two shipments | Same failure |
| Give the shipment its own stable key | Five cases pass | Five cases pass |

The extra replay interrupts delivery after the fake accepts the shipment
and before the worker records completion. Look for
`POST https://shop.test/shipments   expected 1, got 2`.
Both tests need the updated business assertion. Only the explicit table
needs a new row for this response.

For a single known failure, a focused Go test may be simpler. A custom
fake can also target a database commit or queue acknowledgement that the
HTTP client cannot observe. A passing ledger check says nothing about a
real provider's key policy.

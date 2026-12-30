# What if a broker accepts an event before the relay records success?

The [relay](relay_test.go) publishes `evt-42` and marks its outbox row sent
only after the broker replies. The row and the fake broker's ledger survive
redelivery in memory. No broker or database is required.

Core v1.0.0-rc.2 adds the `Run.Boundary` hook used here. Run the commands
one at a time. The first test run should pass. The second disables
deduplication and should fail.

From the repository root with Go 1.27.1 or newer, use the examples module.

```sh
go -C examples test -race -count=1 -v ./outbox
ONCEPROOF_OUTBOX_UNSAFE=1 go -C examples test -race -count=1 -v ./outbox
```

For a standalone test with Go 1.25+, copy only [relay_test.go](relay_test.go)
into an empty directory and run these commands there.

```sh
go mod init example.org/relay
go get github.com/endritv/onceproof@v1.0.0-rc.2
go test -count=1 -v .
ONCEPROOF_OUTBOX_UNSAFE=1 go test -count=1 -v .
```

| Test | What happens with deduplication disabled |
|---|---|
| `TestLostAck` | Fails. The manual test loses the first acknowledgement, verifies the unsent row and accepted event, then retries. |
| `TestAutomatic` | Passes. With no HTTP writes, `StrictFunc` retries only after the relay returns. The row is already marked sent. |
| `TestBoundary` | Fails in `crash_after_boundary_published_1`. The fake calls the hook after acceptance and before the reply. The retry publishes again. |

Look for `committed=[evt-42 evt-42]` in both failures and
`broker events   expected 1, got 2` in the boundary replay.
With deduplication enabled, the same replay makes two attempts and commits
one event.

Only the fake needs the hook. `run.Boundary("published")` schedules an
interruption. `Count` measures commits and `Check` verifies the exact event
and final row. The simulated crash unwinds the handler with a panic.
Use the manual test to exercise the handler's error path on a lost reply.
Confirm a real broker's deduplication policy separately.

## Apply the same test to a unary gRPC write

If your application already uses gRPC, start a fake server with
[`bufconn`](https://pkg.go.dev/google.golang.org/grpc/test/bufconn).
Have it record each accepted shipment before replying. Install this
interceptor on the test client, using the generated full method name
for the write. It needs `context` and `google.golang.org/grpc`.

```go
func afterDispatch(writeMethod string, accepted func()) grpc.UnaryClientInterceptor {
    return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn,
        invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
        err := invoke(ctx, method, req, reply, cc, opts...)
        if err == nil && method == writeMethod {
            accepted()
        }
        return err
    }
}
```

In `StrictFunc` setup, pass `run.Boundary("warehouse")` to
`afterDispatch` and wrap the result with `grpc.WithUnaryInterceptor`.
Make the RPC on the delivery goroutine. Use `Count` for accepted shipments
and `Check` for the shipment ID and the local acknowledgement. A correct
acknowledgement can hide two accepted shipments.

This simulates a stop after a successful RPC, before the application records
the reply. If success can mean rejection, check the response too. To simulate
a server commit followed by an RPC error, have the fake record the write and
return the error. Verify the handler's own retry and the fake ledger.

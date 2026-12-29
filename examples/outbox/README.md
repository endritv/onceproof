# What if a broker accepts an event before the relay records success?

The [relay](relay_test.go) publishes `evt-42` and marks its outbox row sent
only after the broker replies. The row and the fake broker's ledger survive
redelivery in memory. No broker or database is required.

Run the safe control from a checkout of main with Go 1.27.1 or newer.
The hook is unreleased and absent from core v0.2.2 and v1.0.0-rc.1.
The fake deduplicates by event ID across retries.

```sh
go -C examples test -race -count=1 -v ./outbox
```

Now let the fake commit every publish. The following command should fail.

```sh
ONCEPROOF_OUTBOX_UNSAFE=1 go -C examples test -race -count=1 -v ./outbox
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

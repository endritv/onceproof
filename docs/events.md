# Retry evidence in Go test output

A filtered replay can disappear without a skip event. To check which replays
ran, opt in to the experimental v1 attributes with `ONCEPROOF_EVENTS=v1`.
Core v1.0.0-rc.2 adds these attributes. Other values leave them off.
The [optional CLI](cli.md) checks the plan and results for one parent.

The checkout includes adapter changes that report job and workflow
issues. The published Laravel Go adapter v0.2.2 selects core v0.2.2 in a
new module. Even with core RC.2 it lacks adapter-specific issue codes.

From this checkout, run the same payment test in a plain handler and a
Laravel Go job. The examples module requires Go 1.27.1+. The core works
with Go 1.25+.

```sh
cd examples
ONCEPROOF_EVENTS=v1 go test -count=1 -json -run '^TestChargeSurvivesACrash$' ./handler ./job
```

Read Go's `Action: "attr"` records by `Package` and `Test`. Attribute order
doesn't matter. Ignore the copy of each attribute in verbose text output.

| Key | Test | Value |
| --- | --- | --- |
| `onceproof.v1.phase` | Child at entry | `baseline`, `after_work`, `after_response` or `concurrent` |
| `onceproof.v1.replays` | Parent after a successful baseline | Decimal number of scheduled replays, excluding the baseline |
| `onceproof.v1.issue` | Child reporting a problem | `extra_effect`, `missing_effect`, `check_failed`, `state_drift` or `unreachable_response` |

`after_work` covers the handler, a named boundary, a job or a workflow step.
A concurrent pair counts as one replay. Phase marks entry, so a setup error
or skip can still follow. A single-try Laravel job in normal mode can have
zero replays. A failed or filtered baseline has no plan.

For automated checks, select one full parent with one onceproof call.
Require a positive replay count, one baseline and exactly that many other
tagged children. Require all of them, the parent and package to pass, and
the command to exit zero. Treat missing results, skips, conflicting evidence
or an unknown schema as incomplete. Rerun the full parent without filters.

Issue codes can repeat. Some failures, including setup errors, have no code.
A duplicate already reported at an earlier crash point can be omitted from
later reports. Go's terminal test events determine the verdict. The count
covers only what the baseline scheduled. Assert the business outcome with
an independent ledger or [state checks](../CONTRACT.md#state-and-failure-boundaries).

The attributes contain only fixed codes and counts. Go still includes test
names and logs, which can reveal boundary labels and application errors.
Keep secrets out of names and logs. Use trusted tests because any test can
emit attributes.

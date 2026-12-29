#!/usr/bin/env bash
# Exercise the same two bugs in CI and in tools/check.sh.
set -euo pipefail
cd "$(dirname "$0")"
log=$(mktemp)
trap 'rm -f "$log"' EXIT
status=0
ONCEPROOF_STATE_UNSAFE=1 go test -mod=readonly -count=1 -v -run '^Test(BilledReports|InvoicePoints)$' . >"$log" 2>&1 || status=$?
cat "$log"

test "$status" = 1
test "$(grep -c -- '--- FAIL:' "$log")" = 5
if grep -Eq 'panic:|fatal error:|SKIP:|DATA RACE' "$log"; then exit 1; fi
for name in TestBilledReports TestInvoicePoints; do
  grep -Fq -- "--- PASS: $name/normal_run (" "$log"
  grep -Fq -- "--- FAIL: $name (" "$log"
done
for point in 1 2; do
  grep -Fq -- "--- FAIL: TestBilledReports/crash_after_response_$point (" "$log"
done
grep -Fq -- '--- PASS: TestBilledReports/crash_after_response_3 (' "$log"
grep -Fq -- '--- FAIL: TestInvoicePoints/crash_after_reward (' "$log"
test "$(grep -Fc 'Check("billed reports"): got [{a 42} {b 42} {c 42}], want [{a 42} {b 42} {c 99}]' "$log")" = 2
test "$(grep -Fc 'Check("invoice 42"): got 98 reward points, want 49' "$log")" = 1
echo 'Verified the wrong account and double credit.'

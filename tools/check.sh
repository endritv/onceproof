#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'HELP'
Usage: tools/check.sh {core|laravelgo} [TestName]
       tools/check.sh examples
       tools/check.sh all

Pass an exact parent test name for a focused race run. Without a name,
check the module's formatting, dependencies, tests, coverage, vet and lint.
Use examples for safe cases and expected state, checkout and outbox failures.
Use all for both modules, examples and the published API baselines.

Use cached dependencies, golangci-lint v2 and the installed Go compiler
(core 1.25+, adapter and examples 1.27.1+). SQLite and fakes only. No push.
HELP
}

case ${1:-} in
  ""|-h|--help) usage; exit 0 ;;
  core|laravelgo)
    if (( $# > 2 )) || [[ $# == 2 && ! $2 =~ ^Test[A-Za-z0-9_]+$ ]]; then
      usage >&2; exit 2
    fi ;;
  examples|all) if (( $# != 1 )); then usage >&2; exit 2; fi ;;
  *) usage >&2; exit 2 ;;
esac

root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -f "$work/log" "$work/cover.out" "$work/example.test"; rmdir "$work"' EXIT
export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS='' GOPROXY=off GONOPROXY=none
unset ONCEPROOF_DATABASE DATABASE_URL ONCEPROOF_OUTBOX_UNSAFE ONCEPROOF_STATE_UNSAFE

expect_failure() {
  local package=$1 status=0 expected
  shift
  # Compile separately so a build failure can never count as a detected retry.
  go test -mod=readonly -c -o "$work/example.test" "./$package"
  "$work/example.test" -test.v -test.timeout=60s >"$work/log" 2>&1 || status=$?
  cat "$work/log"
  if [[ $status != 1 || $(grep -c -- '--- FAIL:' "$work/log") != 3 ]] ||
    grep -Eq 'panic:|fatal error:|SKIP:|DATA RACE' "$work/log"; then
    echo "Unexpected failure pattern for $package" >&2
    exit 1
  fi
  for expected in "$@"; do
    grep -Fq -- "$expected" "$work/log" || { echo "Missing $expected" >&2; exit 1; }
  done
}

check_examples() {
  go test -mod=readonly -count=1 ./handler ./fixed ./job ./overlap ./timeout ./state ./replay ./outbox

  bash state/verify.sh

  local test=TestCheckoutSurvivesACrash
  expect_failure broken \
    "--- FAIL: $test (" \
    "--- PASS: $test/normal_run (" \
    "--- FAIL: $test/crash_after_send_receipt (" \
    "--- FAIL: $test/crash_after_response_1 (" \
    'email shop.Receipt   expected 1, got 2' \
    'POST https://api.pay.test/v1/charges   expected 1, got 2'
  echo "Verified the two expected checkout failures."

  ONCEPROOF_OUTBOX_UNSAFE=1 expect_failure outbox \
    '--- FAIL: TestLostAck (' \
    '--- PASS: TestAutomatic (' \
    '--- FAIL: TestBoundary (' \
    '--- PASS: TestBoundary/normal_run (' \
    '--- PASS: TestBoundary/crash_after_the_function (' \
    '--- FAIL: TestBoundary/crash_after_boundary_published_1 (' \
    'broker events   expected 1, got 2'
  if [[ $(grep -Fc 'sent=true attempts=2 committed=[evt-42 evt-42]' "$work/log") != 2 ]]; then
    echo "Expected two reports of the duplicate broker event" >&2
    exit 1
  fi
  echo "Verified the manual and named outbox failures."
}

check_module() (
  cd "$root"
  echo "Checking $1"
  if [[ $1 != core ]]; then cd "$1"; fi
  if [[ $# == 2 ]]; then
    go test -mod=readonly -count=1 -race -v -run "^$2$" ./... | tee "$work/log"
    grep -Eq "^--- PASS: $2 " "$work/log" || { echo "No passing $2" >&2; exit 1; }
    exit 0
  fi

  if [[ $1 == core ]]; then
    unformatted=$(gofmt -l ./*.go internal cmd)
  else
    unformatted=$(gofmt -l .)
  fi
  if [[ -n $unformatted ]]; then echo "Run gofmt on $unformatted" >&2; exit 1; fi
  go mod tidy -diff
  if [[ $1 == examples ]]; then
    check_examples
  else
    go test -mod=readonly -race -count=1 -coverpkg=./... -coverprofile="$work/cover.out" ./...
    bash "$root/tools/coverage.sh" "$work/cover.out"
  fi
  go vet ./...
  golangci-lint run
)

if [[ $1 == all ]]; then
  for module in core laravelgo examples; do check_module "$module"; done
  bash "$root/tools/check-api.sh"
else
  check_module "$@"
fi

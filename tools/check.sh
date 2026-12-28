#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'HELP'
Usage: tools/check.sh {core|laravelgo} [TestName]
       tools/check.sh examples
       tools/check.sh all

Pass an exact parent test name for a focused race run. Without a name,
check the module's formatting, dependencies, tests, coverage, vet and lint.
Use examples for the safe cases and the two expected checkout failures.
Use all for both modules, examples and the published API baselines.

Use the installed Go compiler (core 1.25+, others 1.27+), cached dependencies
and golangci-lint v2 for full checks. Uses SQLite and fakes. No push or hook.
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
trap 'rm -f "$work/log" "$work/cover.out" "$work/broken.test"; rmdir "$work"' EXIT
export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS='' GOPROXY=off GONOPROXY=none
unset ONCEPROOF_DATABASE DATABASE_URL

check_examples() {
  go test -mod=readonly -count=1 ./handler ./fixed ./job ./overlap ./timeout ./state

  # Compile separately so a build failure can never count as a detected retry.
  go test -mod=readonly -c -o "$work/broken.test" ./broken
  local status=0 test=TestCheckoutSurvivesACrash
  "$work/broken.test" -test.v -test.timeout=60s >"$work/log" 2>&1 || status=$?
  cat "$work/log"
  if [[ $status != 1 || $(grep -c -- '--- FAIL:' "$work/log") != 3 ]] ||
    grep -Eq 'panic:|fatal error:|SKIP:|DATA RACE' "$work/log"; then
    echo "Expected the checkout and exactly two of its subtests to fail" >&2
    exit 1
  fi
  local expected
  for expected in \
    "--- FAIL: $test (" \
    "--- PASS: $test/normal_run (" \
    "--- FAIL: $test/crash_after_send_receipt (" \
    "--- FAIL: $test/crash_after_response_1 (" \
    'email shop.Receipt   expected 1, got 2' \
    'POST https://api.pay.test/v1/charges   expected 1, got 2'; do
    grep -Fq -- "$expected" "$work/log" || { echo "Missing $expected" >&2; exit 1; }
  done
  echo "Verified the two expected checkout failures."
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
    unformatted=$(gofmt -l ./*.go internal)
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

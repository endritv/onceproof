#!/usr/bin/env bash
# Linux, Go 1.27.1+, strace. Run from anywhere in a checkout.
set -euo pipefail
cd "$(dirname "$0")"
mode=${1:-local}
work=$(mktemp -d)
echo "Mode: $mode. Logs: $work"
command -v strace >/dev/null
export GOWORK=off GOFLAGS='' GOENV=off
go version
lib=github.com/endritv/onceproof
case "$mode" in
  local)
    go test -mod=readonly -c -o "$work/probes" ./testdata/retries ;;
  v0.1.0)
    cp testdata/retries/edge_test.go "$work/"
    cd "$work"
    go mod init example.org/retries
    go get "$lib@$mode" "$lib/laravelgo@$mode" go.laravel.com/db/sqlite@v0.5.0
    go mod verify
    for module in "$lib" "$lib/laravelgo"; do
      [[ $(go list -m "$module") == "$module $mode" ]]
    done
    go test -mod=readonly -c -o probes . ;;
  *) echo "usage: $0 [local|v0.1.0]" >&2; exit 2 ;;
esac
go list -m "$lib" "$lib/laravelgo"
cd "$work"

# Test one case per process. Reject skipped cases and unrelated failures.
check() {
  local name=$1 want=$2 rc=0 log="${1//\//-}.log"
  if [[ $mode == v0.1.0 ]]; then want=${3:-$2}; fi
  strace -f -qq -e trace=network -e signal=none -e inject=socket:error=EPERM \
    -o net.log ./probes -test.v -test.timeout=30s -test.run="^${name//\//$\/^}$" >"$log" 2>&1 || rc=$?
  [[ ! -s net.log ]] || { cat net.log; exit 1; }
  case "$want" in
    pass) [[ $rc == 0 ]] && grep -Fq -- "--- PASS: $name (" "$log" && ! grep -q 'SKIP' "$log" ;;
    skip) [[ $rc == 0 ]] && grep -Fq 'without subtest filters' "$log" && grep -Fq -- '--- SKIP: TestHandler/stable (' "$log" ;;
    panic) [[ $rc == 2 ]] && grep -Fq '(*Worker).Turns(0x0)' "$log" ;;
    *) [[ $rc == 1 ]] && grep -Fq -- "--- FAIL: $name (" "$log" && grep -Fq "$want" "$log" && ! grep -Eq 'SKIP|panic:' "$log" ;;
  esac || { cat "$log"; exit 1; }
  printf '%-44s %s\n' "$name" "$want"
}

duplicate='POST https://pay.test/charges   expected 1, got 2'
for api in TestHandler TestJob TestWorkflow; do
  check "$api/stable" pass
  check "$api/unkeyed" "$duplicate"
  check "$api/blank" "$duplicate" pass
done
for name in padded fragment lowercase; do
  check "TestHandler/$name" pass "$duplicate"
done
check TestJob/fragment pass "$duplicate"
check TestHandler/get pass 'https://pay.test/charges   expected 1, got 2'
check TestHandler/allow pass 'POST https://hooks.test/...   expected 0, got 1'
check TestHandler/put 'PUT https://pay.test/state   expected 1, got 2' pass
for api in TestHandler TestWorkflow; do
  check "$api/collision" 'Count("POST https://pay.test/charges") would hide' pass
done
check TestHandler/stable/crash_after_response_1 skip panic
echo "All observations match $mode. No network syscalls in the test processes."

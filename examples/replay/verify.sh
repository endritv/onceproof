#!/usr/bin/env bash
set -euo pipefail
src=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS=-modcacherw
export GOPATH="$work/path" GOMODCACHE="$work/cache" GORACE=atexit_sleep_ms=0
export GOPROXY=https://proxy.golang.org GOSUMDB=sum.golang.org GOPRIVATE='' GONOPROXY='' GONOSUMDB=''
mkdir "$work/app"
cd "$work/app"
command -v strace >/dev/null
go version
go mod init example.org/checkout
cp "$src/"*.go .
go get github.com/endritv/onceproof@v1.0.0-rc.1
go mod tidy
go mod verify
go list -m all
test "$(go list -m github.com/endritv/onceproof)" = "github.com/endritv/onceproof v1.0.0-rc.1"
if grep -Eq '^[[:space:]]*replace[[:space:]]' go.mod; then exit 1; fi
export GOPROXY=off
test -z "$(gofmt -l .)"
go vet ./...
wc -l *.go

build() {
    go test -race -mod=readonly -c -o checkout.test
}

need() {
    grep -Fq -- "$1" "$log" || { echo "Missing: $1" >&2; cat "$log" >&2; exit 1; }
}

run() {
    local test=$1 count=$2 fail=${3:-} evidence=${4:-} diagnostic=${5:-} status=0 log="$work/output"
    strace -f -qq -e trace=network -e signal=none -e inject=socket:error=EPERM \
        -o "$work/net" ./checkout.test -test.v -test.timeout=30s -test.run "^$test$" >"$log" 2>&1 || status=$?
    if [[ -s "$work/net" ]] || grep -Eq 'SKIP|panic:|fatal error:|DATA RACE|no tests to run' "$log"; then
        cat "$log" "$work/net" >&2
        exit 1
    fi
    cat "$log"
    [[ $(grep -Fc "=== RUN   $test/" "$log") == "$count" ]]
    [[ $(grep -Fc 'deliveries=1 attempts=' "$log") == 1 ]]
    [[ $(grep -Fc 'deliveries=2 attempts=' "$log") == $((count - 1)) ]]
    if [[ -z "$fail" ]]; then
        [[ $status == 0 ]]
        need "--- PASS: $test ("
        [[ $(grep -Fc -- "--- PASS: $test/" "$log") == "$count" ]]
    else
        [[ $status == 1 ]]
        need "--- FAIL: $test/$fail ("
        [[ $(grep -Fc -- '--- FAIL:' "$log") == 2 ]]
        need "$evidence, want"
        if [[ "$test" == TestOnceproof ]]; then need "$diagnostic"; fi
    fi
}

echo '=== Protected writes ==='
build
run TestManual 4
run TestOnceproof 4

echo '=== No charge key ==='
sed 's/o.ID+":pay"/""/' "$src/worker.go" >worker.go
build
e='effects=map[/charges:2 /receipts:1] stage=done'
run TestManual 4 after_charge "$e"
run TestOnceproof 4 crash_after_response_1 "$e" 'POST https://shop.test/charges   expected 1, got 2'

echo '=== No receipt key ==='
sed 's/o.ID+":email"/""/' "$src/worker.go" >worker.go
build
e='effects=map[/charges:1 /receipts:2] stage=done'
run TestManual 4 after_receipt "$e"
run TestOnceproof 4 crash_after_response_2 "$e" 'POST https://shop.test/receipts   expected 1, got 2'

echo '=== Treat charging as complete ==='
sed 's/if o.stage == "done"/if o.stage == "charging" || o.stage == "done"/' "$src/worker.go" >worker.go
build
e='effects=map[/charges:1] stage=charging'
run TestManual 4 after_charge "$e"
run TestOnceproof 4 crash_after_response_1 "$e" 'POST https://shop.test/receipts   expected 1, got 0'

echo '=== Add unkeyed shipment and update the shared business expectation ==='
awk '/o.stage = "done"/ { print "\tif err := post(ctx, client, \"/shipments\", \"\", o.ID); err != nil { return err }" } 1' "$src/worker.go" >worker.go
sed 's|"/receipts": 1|"/receipts": 1, "/shipments": 1|' "$src/fixture_test.go" >fixture_test.go
build
e='effects=map[/charges:1 /receipts:1 /shipments:2] stage=done'
run TestManual 4
run TestOnceproof 5 crash_after_response_3 "$e" 'POST https://shop.test/shipments   expected 1, got 2'

echo '=== Extend the explicit table by one row ==='
awk '/"after_receipt", 2/ {print; print "\t\t{\"after_shipment\", 3},"; next} 1' "$src/manual_test.go" >manual_test.go
build
run TestManual 5 after_shipment "$e"

echo '=== Give the shipment its own key ==='
sed 's|"/shipments", ""|"/shipments", o.ID+":ship"|' worker.go >fixed
mv fixed worker.go
build
run TestManual 5
run TestOnceproof 5
echo 'All expected outcomes matched. No test process used a network syscall.'

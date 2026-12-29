#!/usr/bin/env bash
# Linux, Go 1.27.1+, strace. Test a release as a new consumer outside this tree.
set -euo pipefail

version=${1:-}
adapter=${2-$version}
semver='^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$'
if [[ $# -gt 2 || ! $version =~ $semver || ! $adapter =~ $semver ]]; then
  echo "usage: $0 CORE_VERSION [ADAPTER_VERSION]" >&2
  exit 2
fi
command -v strace >/dev/null
examples=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/consumer"
cd "$work/consumer"

# Only copy the Go sources. The examples module itself uses local replacements.
for package in handler job shop fixed broken; do
  mkdir "$package"
  cp "$examples/$package/"*.go "$package/"
done
sed -i 's|github.com/endritv/onceproof/examples/shop|example.org/consumer/shop|g' {fixed,broken}/*.go

export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS=-modcacherw
export GOPATH="$work/gopath" GOMODCACHE="$work/cache"
export GOPROXY=https://proxy.golang.org,direct GOSUMDB=sum.golang.org GOPRIVATE='' GONOPROXY='' GONOSUMDB=''
go version
go mod init example.org/consumer
core=github.com/endritv/onceproof
check_version() {
  local resolved
  resolved=$(go list -m "$1")
  echo "$resolved"
  [[ $resolved == "$1 $2" ]]
}

# Requesting both versions up front can mask a stale core requirement.
go get "$core/laravelgo@$adapter"
resolved=$(go list -m "$core")
echo "Adapter alone selected $resolved"
[[ $resolved == "$core $adapter" ]]

go get "$core@$version" "$core/laravelgo@$adapter"
go get ./shop
go mod verify
if grep -E '^[[:space:]]*replace\b' go.mod; then exit 1; fi
check_version "$core" "$version"
check_version "$core/laravelgo" "$adapter"

check_replay() {
  local package=$1 trace=$2 rc=0
  strace -f -qq -e trace=network -e signal=none -e inject=socket:error=EPERM \
    -o "$trace" "./$package.test" -test.v -test.timeout=60s >test.log 2>&1 || rc=$?
  cat test.log "$trace"
  if grep -Eq 'SKIP|panic:|fatal error:' test.log; then exit 1; fi
  if [[ $package == broken ]]; then
    [[ $rc == 1 ]]
    grep -Fq -- '--- FAIL: TestCheckoutSurvivesACrash (' test.log
    grep -Fq 'POST https://api.pay.test/v1/charges   expected 1, got 2' test.log
    grep -Fq 'email shop.Receipt   expected 1, got 2' test.log
  else
    [[ $rc == 0 ]]
    grep -Eq '^--- PASS: Test(Charge|Checkout)SurvivesACrash ' test.log
    grep -Fq '/crash_after_response_1 (' test.log
  fi
}

# Build separately so a compile error can never count as a detected duplicate.
export GOPROXY=off
for package in handler fixed job broken; do
  go test -mod=readonly -c -o "$package.test" "./$package"
  trace="$package.net"
  check_replay "$package" "$trace"

  # strace can lose the syscall name as a thread exits. Retry only a lone
  # detach marker after checking the test result. Require a clean trace.
  detached='^[0-9]+[[:blank:]]+[?]{3}[(] <detached [.]{3}>$'
  if [[ $(<"$trace") =~ $detached ]]; then
    trace="$package-retry.net"
    echo "Incomplete strace output for $package, tracing the same binary once more" >&2
    check_replay "$package" "$trace"
  fi
  [[ ! -s "$trace" ]]
done
echo "All published consumer checks passed for core $version and adapter $adapter. No network syscalls in the verified traces."

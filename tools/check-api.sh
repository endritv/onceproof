#!/usr/bin/env bash
# Compare every public package in each module with its published baseline.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export GOWORK=off GOTOOLCHAIN=local
(
  cd "$root/tools"
  go mod tidy -diff
  go build -mod=readonly -o "$work/apidiff" golang.org/x/exp/cmd/apidiff
)

compare() {
  local dir=$1 module=$2 version=$3
  test "$(cd "$root/$dir" && go list -m)" = "$module"
  echo "Checking $module against $version"
  # Consume the tag as a dependency so its checkout-only replacements are ignored.
  local consumer
  consumer=$(mktemp -d "$work/consumer.XXXXXXXX")
  (
    cd "$consumer"
    go mod init example.org/apicheck
    go get "$module@$version"
    test "$(go list -m "$module")" = "$module $version"
    go mod verify
    "$work/apidiff" -m -w "$work/baseline" "$module"
  )
  (
    cd "$root/$dir"
    "$work/apidiff" -m -w "$work/candidate" "$module"
  )
  # apidiff exits successfully even when it reports incompatible changes.
  "$work/apidiff" -m -incompatible "$work/baseline" "$work/candidate" | tee "$work/report"
  test ! -s "$work/report"
}

compare . github.com/endritv/onceproof v0.2.2
compare laravelgo github.com/endritv/onceproof/laravelgo v0.2.2

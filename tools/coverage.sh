#!/usr/bin/env bash
set -euo pipefail
profile=${1:-cover.out}
# Let Go validate the format and report its merged total.
go tool cover -func="$profile" | awk '
  /^total:/ {print; totals++; percent=$3}
  END {if (totals != 1 || percent != "100.0%") exit 1}
'
# A rounded total can hide a missed statement. With -coverpkg each test
# binary can contribute hits to the same source block, so merge them first.
awk '
  NR > 1 {statements[$1]=$2; hits[$1]+=$3}
  END {
    for (block in statements) {
      total+=statements[block]
      if (statements[block] && !hits[block]) {
        print "Uncovered:", block
        missed+=statements[block]
      }
    }
    print total-missed "/" total " statements covered"
    if (!total || missed) exit 1
  }
' "$profile"

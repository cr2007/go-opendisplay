#!/usr/bin/env bash
# Runs go test with the given arguments and no cached results. It fails on a failed
# test, and on a skipped test that test-skips.txt does not allow for this run.
set -uo pipefail
list=${TEST_SKIPS:-$(dirname "$0")/test-skips.txt}
log=$(mktemp)
go test -v -count=1 "$@" 2>&1 | tee "$log" | grep -vE '^[[:space:]]*(=== |--- PASS)'
rc=${PIPESTATUS[0]}
where="any|$(go env GOOS GOARCH | paste -sd "|" -)"
case " $* " in *" -short "*) where="$where|short" ;; esac
bad=$(sed -nE 's/^[[:space:]]*--- SKIP: ([^ ]+).*/\1/p' "$log" | sort -u |
	grep -vxFf <(grep -E "^($where) " "$list" | cut -d' ' -f2))
if [ -n "$bad" ]; then
	printf 'Skipped, and scripts/test-skips.txt does not allow it here:\n%s\n' "$bad"
	exit 1
fi
exit "$rc"

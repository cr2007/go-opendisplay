#!/usr/bin/env bash
# Runs go test with the given arguments. The last one is the packages, also as a list in one argument. It fails on a failed test, on a
# skipped test that test-skips.txt does not allow for this run, and when no test ran.
# TEST_FRESH=1 takes no result from the Go test cache, but fills it.
# TEST_SHADOW=1 runs each package that came from the cache a second time, without it.
set -uo pipefail
list=${TEST_SKIPS:-$(dirname "$0")/test-skips.txt}
log=$(mktemp) || exit 1
run() { go test -v "$@" 2>&1 | tee -a "$log" | grep -vE '^[[:space:]]*(=== |--- PASS)'; return "${PIPESTATUS[0]}"; }

if [ -n "${TEST_FRESH:-}" ]; then go clean -testcache || exit 1; fi
# shellcheck disable=SC2086,SC2068 # one word for each package
run "${@:1:$#-1}" ${!#}
rc=$?
cached=$(sed -nE 's/^ok[[:space:]]+([^[:space:]]+)[[:space:]]+\(cached\).*/\1/p' "$log")
if [ -n "${TEST_SHADOW:-}" ] && [ "$rc" = 0 ]; then
	# shellcheck disable=SC2086
	if [ -n "$cached" ] && ! run -count=1 "${@:1:$#-1}" $cached; then
		echo "A package passed from the cache and failed in a fresh run: a wrong cached result or a flaky test."
		exit 1
	fi
	echo "shadow: $(grep -c . <<< "$cached") packages from the cache pass a fresh run too"
fi
where="any|$(go env GOOS GOARCH | paste -sd "|" -)"
case " $* " in *" -short "*) where="$where|short" ;; esac
bad=$(sed -nE 's/^[[:space:]]*--- SKIP: ([^ ]+).*/\1/p' "$log" | sort -u |
	grep -vxFf <(grep -E "^($where) " "$list" | cut -d' ' -f2))
if [ -n "$bad" ]; then
	printf 'Skipped, and scripts/test-skips.txt does not allow it here:\n%s\n' "$bad"
	exit 1
fi
if ! grep -q -- '--- PASS' "$log"; then
	echo "No test ran."
	exit 1
fi
exit "$rc"

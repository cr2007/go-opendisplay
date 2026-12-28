#!/usr/bin/env bash
# Fails when a function has a cognitive complexity (gocognit) above 15 and
# scripts/cognit-baseline.txt does not hold it at that score. A higher score or a
# new function fails: make it simpler. A lower score also fails until
# UPDATE_COGNIT_BASELINE=1 lowers the baseline. The update never adds a function
# and never raises a score. Tests, tools/ and .claude/ are out of scope.
set -euo pipefail
export LC_ALL=C
cd "$(dirname "$0")/.."
base=scripts/cognit-baseline.txt
now=$({ go run github.com/uudashr/gocognit/cmd/gocognit@v1.3.0 -over 15 \
	-ignore '_test\.go$|(^|/)testdata/|(^|/)\.claude/|(^|/)tools/|(^|/)bench-results/' . 2>/dev/null || true; } |
	awk '{print $2 "." $3, $1}' | sort)
if [ -z "$now" ]; then
	echo "cognit-ratchet: gocognit gave no result (no network?); the baseline did not change" >&2
	exit 1
fi

if [ "${UPDATE_COGNIT_BASELINE:-}" = 1 ]; then
	join "$base" <(echo "$now") | awk '{print $1, ($3 < $2 ? $3 : $2)}' > "$base.new"
	mv "$base.new" "$base"
	exit 0
fi

diff=$(join -a1 -a2 -e 0 -o 0,1.2,2.2 "$base" <(echo "$now") | awk '$2 != $3')
if [ -n "$diff" ]; then
	echo "cognit-ratchet: function, baseline, now (15 or less counts as 0):" >&2
	echo "$diff" >&2
	exit 1
fi

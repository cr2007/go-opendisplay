#!/usr/bin/env bash
# Checks the tests that the commits since BASE add or remove. Usage: scripts/new-tests.sh BASE
#   - A new test must pass 20 times under CPU load, on 1 and 4 CPUs, in 5 min for a package.
#     The race job runs it with the race detector.
#   - A new test must fail on the code of BASE. If it passes there, a commit needs the trailer
#     "Test-Proof: NAME: what was broken to see it fail".
#   - A removed test needs the trailer "Test-Removed: NAME: why nothing is lost".
# It does not see a new case in an old test. LOAD is the count of busy loops, LIMIT the 5 min.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
base=$(git merge-base "$1" HEAD) head=$(git rev-parse HEAD)
tmp=$(mktemp -d)
bad=0

names() { git grep -hoE '^func (Test|Fuzz)[A-Za-z0-9_]+\(' "$1" -- '*_test.go' | sed -E 's/^func (.*)\(/\1/' | grep -vx TestMain | sort -u || true; }
has() { git log --format="%(trailers:key=$1,valueonly)" "$base..$head" | grep -qE "^$2:? "; }
names "$base" > "$tmp/old"
names "$head" > "$tmp/new"

for t in $(comm -23 "$tmp/old" "$tmp/new"); do
	has Test-Removed "$t" || { echo "FAIL $t is gone. Add the trailer \"Test-Removed: $t: reason\" to a commit."; bad=1; }
done
added=$(comm -13 "$tmp/old" "$tmp/new")
if [ -z "$added" ]; then
	echo "No new test."
	exit $bad
fi

# The old code with the new test files.
git worktree add -q --detach "$tmp/before" "$base"
calm() { kill $(jobs -p) 2>/dev/null || true; wait 2>/dev/null || true; }
trap 'calm; git worktree remove --force "$tmp/before"' EXIT
git diff --name-only -z --diff-filter=d "$base" "$head" -- '*_test.go' '*/testdata/*' 'testdata/*' |
	xargs -0 git -C "$tmp/before" checkout -q "$head" --

left=$added
for dir in $(git grep -lE "^func ($(paste -sd '|' - <<< "$added"))\(" "$head" -- '*_test.go' | sed 's/^[^:]*://' | xargs -n1 dirname | sort -u); do
	here=$(go test -list '.*' "./$dir" | grep -xF "$added" || true)
	[ -n "$here" ] || continue
	left=$(grep -vxF "$here" <<< "$left" || true)
	run="^($(paste -sd '|' - <<< "$here"))\$"
	old=$(cd "$tmp/before" && go test -v -count=1 -run "$run" "./$dir" 2>&1 || true)
	if grep -qE '\[(build|setup) failed\]' <<< "$old"; then echo "./$dir does not build without the change: $(paste -sd ' ' - <<< "$here")"; fi
	for t in $here; do
		if grep -qE "^--- PASS: $t " <<< "$old" && ! has Test-Proof "$t"; then
			echo "FAIL $t passes without the change. Make it fail there, or add the trailer \"Test-Proof: $t: what was broken\"."
			bad=1
		fi
	done
	for _ in $(seq "${LOAD:-$((2 * $(nproc)))}"); do while :; do :; done & done
	if go test -count=10 -cpu 1,4 -timeout "${LIMIT:-5m}" -run "$run" "./$dir" > "$tmp/out" 2>&1; then
		echo "ok   ./$dir, 20 runs under load: $(paste -sd ' ' - <<< "$here")"
	elif grep -q '^panic: test timed out' "$tmp/out"; then
		echo "FAIL ./$dir needs more than 5 min for 20 runs under load. Make these tests shorter: $(paste -sd ' ' - <<< "$here")"
		bad=1
	else
		echo "FAIL ./$dir is not stable in 20 runs under load: $(paste -sd ' ' - <<< "$here")"
		grep -E '^ *--- FAIL|^panic:|^ +[a-z0-9_]+_test\.go:' "$tmp/out" | sed 40q || true
		bad=1
	fi
	calm
done
[ -z "$left" ] || echo "not on this system: $(paste -sd ' ' - <<< "$left")"
exit $bad

#!/usr/bin/env bash
# Checks the tests that the commits since BASE add or remove. Usage: scripts/new-tests.sh BASE
#   - A new test must fail on the code of BASE. If it passes there, a commit needs the trailer
#     "Test-Proof: NAME: what was broken to see it fail".
#   - A new test must pass 20 times under CPU load, on 1 and 4 CPUs, in 5 min for a package.
#     The race job runs it with the race detector.
#   - A removed test needs the trailer "Test-Removed: NAME: why nothing is lost".
# It does not see a new case in an old test. LOAD is the count of busy loops, LIMIT the 5 min.
set -euo pipefail
export LC_ALL=C
cd "$(git rev-parse --show-toplevel)"
base=$(git merge-base "$1" HEAD) head=$(git rev-parse HEAD)
tmp=$(mktemp -d)
bad=0
fail() { echo "FAIL $*"; bad=1; }

# "folder name" of each test
names() {
	git grep -oE '^func (Test|Fuzz)[A-Za-z0-9_]+\(' "$1" -- '*_test.go' |
		sed -E 's/^[^:]*:(.*):func (.*)\($/\1 \2/; s#^[^/ ]+ #./& #; s#/[^/ ]+ +# #' | grep -v ' TestMain$' | sort -u || true
}
# grep reads to the end: git log fails on a closed pipe.
has() { git log --format="%(trailers:key=$1,valueonly)" "$base..$head" | grep -E "^$2:? " > /dev/null; }
names "$base" > "$tmp/old"
names "$head" > "$tmp/new"

while read -r dir t; do
	has Test-Removed "$t" || fail "$t in ./$dir is gone. Add the trailer \"Test-Removed: $t: reason\" to a commit."
done < <(comm -23 "$tmp/old" "$tmp/new")
comm -13 "$tmp/old" "$tmp/new" > "$tmp/added"
if [ ! -s "$tmp/added" ]; then
	echo "No new test."
	exit $bad
fi

# The old code with the test files of now.
git worktree add -q --detach "$tmp/before" "$base"
calm() { kill $(jobs -p) 2>/dev/null || true; wait 2>/dev/null || true; }
trap 'calm; git worktree remove --force "$tmp/before"' EXIT
changed() { git diff --no-renames --name-only -z --diff-filter="$1" "$base" "$head" -- '*_test.go' '*/testdata/*' 'testdata/*'; }
changed D | xargs -0 -r git -C "$tmp/before" rm -q --
changed d | xargs -0 git -C "$tmp/before" checkout -q "$head" --

for dir in $(cut -d' ' -f1 "$tmp/added" | uniq); do
	want=$(awk -v dir="$dir" '$1 == dir { print $2 }' "$tmp/added")
	if ! go test -list '.*' "./$dir" > "$tmp/out" 2>&1; then
		fail "./$dir does not build:"
		sed 40q "$tmp/out"
		continue
	fi
	here=$(grep -xF "$want" "$tmp/out" || true)
	missing=$(grep -vxF "$here" <<< "$want" || true)
	[ -z "$missing" ] || echo "./$dir: not run, another system or build tag:" $missing
	[ -n "$here" ] || continue

	# Each test runs alone on the old code, because a panic ends all.
	bin=$tmp/$(tr / _ <<< "$dir").test
	if (cd "$tmp/before" && go test -c -o "$bin" "./$dir") > "$tmp/out" 2>&1 && [ -x "$bin" ]; then
		for t in $here; do
			old=$(cd "$tmp/before/$dir" && "$bin" -test.v -test.timeout "${LIMIT:-5m}" -test.run "^$t\$" 2>&1 || true)
			if grep -qE "^--- PASS: $t " <<< "$old" && ! has Test-Proof "$t"; then
				fail "$t passes without the change. Make it fail there, or add the trailer \"Test-Proof: $t: what was broken\"."
			fi
		done
	else
		echo "./$dir does not build without the change:" $here
	fi

	for _ in $(seq "${LOAD:-$((2 * $(nproc)))}"); do while :; do :; done & done
	if go test -v -count=10 -cpu 1,4 -timeout "${LIMIT:-5m}" -run "^($(paste -sd '|' - <<< "$here"))\$" "./$dir" > "$tmp/out" 2>&1; then
		echo "ok   ./$dir, 20 runs under load:" $here
		for t in $here; do
			grep -qE "^--- PASS: $t " "$tmp/out" || fail "$t did not run: it skips."
		done
	elif grep -q '^panic: test timed out' "$tmp/out"; then
		fail "./$dir needs more than 5 min for 20 runs under load. Make these tests shorter:" $here
	else
		fail "./$dir is not stable in 20 runs under load:" $here
		grep -E '^ *--- FAIL|^panic:|^ +[a-z0-9_]+_test\.go:' "$tmp/out" | sed 40q || true
	fi
	calm
done
exit $bad

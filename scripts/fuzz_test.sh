#!/usr/bin/env bash
# Tests scripts/fuzz.sh on a small module: FuzzGood never fails, FuzzBad fails at once, FuzzWide fails only as 32-bit code.
# Usage: scripts/fuzz_test.sh
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
cd "$tmp" && git init -q . && mkdir a b || exit 1
fail=0
printf 'module example.com/m\n\ngo 1.27\n' > go.mod
body() { printf 'package %s\n\nimport "testing"\n' "$1"; }
target() { printf '\nfunc %s(f *testing.F) { f.Add(1); f.Fuzz(func(t *testing.T, n int) { if %s { t.Fatal("bad") } }) }\n' "$@"; }

expect() { # name, exit code, arguments of fuzz.sh, then each text that the output must hold
	local name=$1 want=$2 args=$3 got missing=
	shift 3
	# shellcheck disable=SC2086 # one word for each argument
	"$root/scripts/fuzz.sh" $args > out 2>&1
	got=$?
	for text in "$@"; do grep -qF -- "$text" out || missing="$missing, no \"$text\""; done
	if [ $got != "$want" ] || [ -n "$missing" ]; then
		echo "FAIL $name: exit code $got$missing"; sed 's/^/     /' out; fail=1
	else
		echo "ok   $name"
	fi
	find a/testdata b/testdata -type f -delete 2> /dev/null
}
echo 'package a' > a/a_test.go
expect "no target" 1 "0 1 10x 10x" "has no target"
{ body a; target FuzzGood false; } > a/a_test.go
expect "a good target" 0 "0 1 10x 10x" "1 targets"
{ body b; target FuzzBad 'n != 1'; target FuzzGood false; target FuzzWide '^uint(0)>>32 == 0'; } > b/b_test.go
expect "a failure gives the names and the input, and does not stop the others" 1 "0 1 1000x 1000x" \
	"these targets failed: FuzzBad(amd64) FuzzBad(386) FuzzWide(386)" "::error::b/testdata/fuzz/FuzzBad/" "4 targets"
for part in 0 1 2; do "$root/scripts/fuzz.sh" $part 3 1x 1x 2>&1 | grep '^== ' | grep -v ' 386 '; done | sort > parts
[ "$(wc -l < parts)" = 4 ] && [ "$(uniq parts | wc -l)" = 4 ] && echo "ok   each target is in one part" || { echo "FAIL each target is in one part"; cat parts; fail=1; }
printf 'package b\n\nimport "testing"\n\nfunc FuzzSkip(f *testing.F) { f.Skip("no tool") }\n' > b/b_test.go
expect "a target that skips itself" 1 "0 1 10x 10x" "FuzzSkip(amd64, no input ran)"
echo 'package b; func' > b/b_test.go
expect "a package that does not build" 1 "0 1 10x 10x" "expected 'IDENT'"
exit $fail

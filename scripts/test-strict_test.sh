#!/usr/bin/env bash
# Tests scripts/test-strict.sh with a fake go command.
# Usage: scripts/test-strict_test.sh
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
fail=0

# The fake prints $FAKE_OUT for go test, and $FAKE_OS and arm for go env GOOS GOARCH.
# For a run with -count=1 it prints $FAKE_FRESH and exits with $FAKE_FRESH_RC.
printf '%s\n' '#!/usr/bin/env bash' \
	'if [ "$1" = env ]; then printf "%s\n" "$FAKE_OS" arm; exit; fi' \
	'echo "$*" >> "$FAKE_ARGS"; [ "$1" = clean ] && exit' \
	'case " $* " in *" -count=1 "*) printf "%s\n" "$FAKE_FRESH"; exit "${FAKE_FRESH_RC:-0}" ;; esac' \
	'printf "%s\n" "$FAKE_OUT"; exit "${FAKE_RC:-0}"' > "$tmp/go"
chmod +x "$tmp/go"
export PATH=$tmp:$PATH FAKE_ARGS=$tmp/args FAKE_OS=linux
export TEST_SKIPS=$tmp/skips TEST_FRESH='' TEST_SHADOW=''
printf '%s\n' '# where test' 'any TestHelper' 'windows TestModes' 'short TestSlow' 'linux TestShells/tcsh' 'arm TestQEMU' > "$TEST_SKIPS"

expect() { # name, want (pass or fail), text the output must hold, arguments
	out=$("$root/scripts/test-strict.sh" "${@:4}" 2>&1) && got=pass || got=fail
	if [ "$got" = "$2" ] && [[ $out == *"$3"* ]]; then
		echo "ok   $1"
	else
		echo "FAIL $1: got $got, want $2 with \"$3\""
		echo "$out" | sed 's/^/     /'
		fail=1
	fi
}

calls() { # name, the go commands that the last run must have made
	if [ "$(cat "$FAKE_ARGS")" = "$2" ]; then echo "ok   $1"; else echo "FAIL $1: $(cat "$FAKE_ARGS")"; fail=1; fi
	: > "$FAKE_ARGS"
}

export FAKE_FRESH='' FAKE_OUT='--- PASS: TestA (0.00s)
ok  	example.com/m	0.1s'
expect "no skip" pass "ok  	example.com/m" ./...
calls "the arguments" "test -v ./..."
TEST_FRESH=1 expect "fresh" pass "ok  	example.com/m" -short ./...
calls "fresh drops the old results first" "clean -testcache
test -v -short ./..."

# The second pass runs what came from the cache.
mixed=$'--- PASS: TestA\nok  \texample.com/m\t0.1s\n--- PASS: TestB\nok  \texample.com/m/b\t(cached)\n--- PASS: TestC\nok  \texample.com/m/c\t(cached)'
FAKE_OUT=$mixed expect "cached results count" pass "(cached)" ./...
calls "no second pass without the shadow mode" "test -v ./..."
FAKE_FRESH=$'--- PASS: TestB' FAKE_OUT=$mixed TEST_SHADOW=1 expect "shadow" pass "shadow: 2 packages from the cache pass a fresh run too" -race -skip X ./...
calls "shadow runs only the cached packages" "test -v -race -skip X ./...
test -v -count=1 -race -skip X example.com/m/b example.com/m/c"
FAKE_FRESH=$'--- PASS: TestB' FAKE_OUT=$mixed TEST_SHADOW=1 expect "shadow with a list of packages" pass "2 packages" -short $'example.com/m\nexample.com/m/b\nexample.com/m/c'
calls "the list is one argument" "test -v -short example.com/m example.com/m/b example.com/m/c
test -v -count=1 -short example.com/m/b example.com/m/c"
FAKE_FRESH=$'--- FAIL: TestB' FAKE_FRESH_RC=1 FAKE_OUT=$mixed TEST_SHADOW=1 expect "an escape" fail "passed from the cache and failed in a fresh run" ./...
FAKE_FRESH=$'--- PASS: TestB\n--- SKIP: TestNew (0.00s)' FAKE_OUT=$mixed TEST_SHADOW=1 expect "a skip in the second pass" fail "TestNew" ./...
: > "$FAKE_ARGS"
TEST_SHADOW=1 expect "shadow with nothing cached" pass "shadow: 0 packages" ./...
calls "no second pass for an empty list" "test -v ./..."
FAKE_RC=1 expect "a failed test" fail "example.com/m" ./...
FAKE_OUT=$'--- PASS: TestA\n--- SKIP: TestHelper (0.00s)' expect "allowed everywhere" pass "" ./...
FAKE_OUT=$'--- PASS: TestA\n--- SKIP: TestNew (0.00s)' expect "not in the list" fail "TestNew" ./...
FAKE_OUT=$'--- PASS: TestA\n--- SKIP: TestModes (0.00s)' expect "allowed on another system" fail "TestModes" ./...
FAKE_OS=windows FAKE_OUT=$'--- PASS: TestA\n--- SKIP: TestModes (0.00s)' expect "allowed on this system" pass "" ./...
FAKE_OUT=$'--- PASS: TestA\n--- SKIP: TestSlow (0.00s)' expect "short only, full run" fail "TestSlow" ./...
FAKE_OUT=$'--- PASS: TestA\n--- SKIP: TestSlow (0.00s)' expect "short only, short run" pass "" -race -short ./...
FAKE_OUT=$'--- PASS: TestA\n    --- SKIP: TestShells/tcsh (0.00s)' expect "allowed subtest" pass "" ./...
FAKE_OUT=$'--- PASS: TestA\n    --- SKIP: TestShells/fish (0.00s)' expect "another subtest" fail "TestShells/fish" ./...
FAKE_OUT=$'--- PASS: TestA\n--- SKIP: TestQEMU (0.00s)' expect "allowed on this CPU" pass "" ./...
FAKE_OUT=$'--- PASS: TestA\n--- SKIP: TestHelperTwo (0.00s)' expect "a longer name" fail "TestHelperTwo" ./...
FAKE_OUT='ok  	example.com/m	0.1s [no tests to run]' expect "no test" fail "No test ran" -run NoSuchTest ./...

exit $fail

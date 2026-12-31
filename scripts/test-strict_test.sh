#!/usr/bin/env bash
# Tests scripts/test-strict.sh with a fake go command.
# Usage: scripts/test-strict_test.sh
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
fail=0

# The fake prints $FAKE_OUT for go test, and $FAKE_OS and arm for go env GOOS GOARCH.
printf '%s\n' '#!/usr/bin/env bash' \
	'if [ "$1" = env ]; then printf "%s\n" "$FAKE_OS" arm; exit; fi' \
	'echo "$*" > "$FAKE_ARGS"; printf "%s\n" "$FAKE_OUT"; exit "${FAKE_RC:-0}"' > "$tmp/go"
chmod +x "$tmp/go"
export PATH=$tmp:$PATH FAKE_ARGS=$tmp/args FAKE_OS=linux
export TEST_SKIPS=$tmp/skips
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

export FAKE_OUT='--- PASS: TestA (0.00s)
ok  	example.com/m	0.1s'
expect "no skip" pass "ok  	example.com/m" ./...
[ "$(cat "$FAKE_ARGS")" = "test -v -count=1 ./..." ] || { echo "FAIL arguments: $(cat "$FAKE_ARGS")"; fail=1; }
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

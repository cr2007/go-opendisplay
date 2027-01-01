#!/usr/bin/env bash
# Tests scripts/new-tests.sh on small Go modules in a temporary folder.
# Usage: scripts/new-tests_test.sh
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
res=$(mktemp -d) left=$(mktemp -d)
n=0
export LOAD=1 GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com

start() { # a module with one function and one test, as the old state
	if [ $((++n % 4)) = 0 ]; then wait; fi
	cd "$(mktemp -d)" || exit 1
	git init -q -b main && git config commit.gpgsign false
	printf 'module example.com/m\n\ngo 1.27\n' > go.mod
	printf 'package m\n\nfunc Double(n int) int { return n + n + 1 }\n' > m.go
	printf 'package m\n\nimport "testing"\n\nfunc TestOld(t *testing.T) { _ = Double(1) }\n' > m_test.go
	git add . && git commit -qm old
}
add() { printf '\nfunc %s(t *testing.T) { %s }\n' "$1" "$2" >> m_test.go; }
fix() { printf 'package m\n\nfunc Double(n int) int { return n + n }\n' > m.go; }
expect() { # name, want (pass or fail), text the output must hold, commit message
	git add . && git commit -qm "$4"
	check "$@" &
}
check() {
	out=$(TMPDIR=$left "$root/scripts/new-tests.sh" HEAD~1 2>&1) && got=pass || got=fail
	if [ "$got" = "$2" ] && [[ $out == *"$3"* ]]; then
		echo "ok   $1"
	else
		echo "FAIL $1: got $got, want $2 with \"$3\""
		echo "$out" | sed 's/^/     /'
		: > "$res/$BASHPID"
	fi
}
good='if Double(2) != 4 { t.Fatal() }'

start; fix; expect "no new test" pass "No new test" "fix"
start; fix; add TestGood "$good"; expect "fails on the old code" pass "20 runs under load: TestGood" "fix"
start; fix; add TestEmpty 't.Log(Double(2))'; expect "passes on the old code" fail "TestEmpty passes without the change" "fix"
start; fix; add TestGood "$good"; add TestEmpty ''; expect "one good, one useless" fail "TestEmpty passes without the change" "fix"
start; add TestMore 'if Double(1) == 0 { t.Fatal() }'
expect "only a test, with a proof" pass "TestMore" $'test\n\nTest-Proof: TestMore: returned 0 from Double, and it failed'
start; add TestMore ''; expect "a proof for another test" fail "TestMore passes without the change" $'test\n\nTest-Proof: TestMoreThan: text'
start; printf 'package m\n\nfunc Triple(n int) int { return 3 * n }\n' > t.go; add TestTriple 'if Triple(1) != 3 { t.Fatal() }'
expect "needs new code to build" pass "need the change to build: TestTriple" "feat"
start; fix; add TestShaky 'if runs++; runs%7 == 0 { t.Fatal() }; if Double(2) != 4 { t.Fatal() }'; printf '\nvar runs int\n' >> m_test.go
expect "not stable" fail "not stable in 20 runs under load: TestShaky" "fix"
start; fix; printf 'package m\n\nimport ("testing"; "time")\n\nfunc TestOld(t *testing.T) {}\n' > m_test.go; add TestSlow "time.Sleep(time.Second); $good"
LIMIT=2s expect "too slow" fail "needs more than 5 min" "fix"
start; fix; printf 'package m\n' > m_test.go; expect "a removed test" fail "TestOld in ./. is gone" "fix"
start; fix; printf 'package m\n' > m_test.go
expect "a removed test with a reason" pass "" $'fix\n\nTest-Removed: TestOld: TestGood holds the same rule'
start; fix; printf '//go:build windows\n\npackage m\n\nimport "testing"\n\nfunc TestWin(t *testing.T) {}\n' > w_test.go
expect "a test of another system" pass "another system or build tag: TestWin" "fix"

# The old and the new file of a rename hold the same tests.
start; fix; git mv m_test.go n_test.go; printf '\nfunc TestUseless(t *testing.T) {}\n' >> n_test.go
expect "a renamed file" fail "TestUseless passes without the change" "fix"
start; fix; add TestCrash 'if Double(2) != 4 { panic("old") }'; add TestUseless ''
expect "a crash beside a useless test" fail "TestUseless passes without the change" "fix"
other() { mkdir b; printf 'package b\n\nimport "testing"\n\nfunc TestOld(t *testing.T) {}\n' > b/b_test.go; }
start; fix; other; add TestGood "$good"; expect "a known name in another package" fail "./b, 20 runs under load: TestOld" "fix"
start; other; git add . && git commit -qm two; fix; git rm -qf b/b_test.go
expect "one of two tests with the same name" fail "TestOld in ./b is gone" "fix"
start; fix; printf 'package m\n\nfunc Triple(n int) int { return 3 * n }\n' > t.go; add TestUseless ''
printf 'package m\n\nimport "testing"\n\nfunc TestTriple(t *testing.T) { if Triple(1) != 3 { t.Fatal() } }\n' > t_test.go
expect "a useless test beside a file with new code" fail "TestUseless passes without the change" "feat"
start; fix; mkdir b; printf 'package b\n\nfunc One() int { return 1 }\n' > b/b.go; printf 'package b\n\nimport "testing"\n\nfunc TestOne(t *testing.T) { if One() != 1 { t.Fatal() } }\n' > b/b_test.go
expect "a new package" pass "need the change to build: TestOne" "feat"
start; fix; add TestSkips 't.Skip()'; expect "a test that skips" fail "TestSkips did not run" "fix"
start; fix; add TestBroken 'undefined()'; expect "a test that does not build" fail "undefined: undefined" "fix"
# git log still writes when grep has its answer.
start; printf 'package m\n' > m_test.go; git commit -qam two
for i in $(seq 60); do git commit -q --allow-empty -m "$i"; done
git commit -q --allow-empty -m $'last\n\nTest-Removed: TestOld: text'
many() { for _ in $(seq 60); do "$root/scripts/new-tests.sh" HEAD~62 > /dev/null 2>&1 || return 1; done; }
if many; then echo "ok   a trailer in a long history"; else echo "FAIL a trailer in a long history"; : > "$res/many"; fi

wait
if [ -z "$(ls "$left")" ]; then echo "ok   leaves no folder"; else echo "FAIL leaves a folder"; : > "$res/left"; fi
[ -z "$(ls "$res")" ]

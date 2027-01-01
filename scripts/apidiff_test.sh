#!/usr/bin/env bash
# Tests scripts/apidiff.sh in temporary repositories with a fake apidiff.
# Usage: scripts/apidiff_test.sh (needs go and git, not apidiff)
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
script=$root/scripts/apidiff.sh
# Hermetic git: no user config, a fixed identity, no signing.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.invalid
tmp=$(mktemp -d)
fail=0
mkdir "$tmp/left"

# The fake writes an empty export file for -w and logs the package; a compare
# prints $FAKE_APIDIFF, as apidiff -incompatible prints "- MESSAGE" lines.
export APIDIFF=$tmp/apidiff FAKE_LOG=$tmp/log
printf '%s\n' '#!/usr/bin/env bash' \
	'if [ "$1" = -w ]; then : > "$2"; echo "$3" >> "$FAKE_LOG"; else printf "%s" "${FAKE_APIDIFF:-}"; fi' > "$APIDIFF"
chmod +x "$APIDIFF"

repo() {
	d=$tmp/$1
	git init -q -b main "$d"
	printf 'module example.com/m\n\ngo 1.22\n' > "$d/go.mod"
	mkdir -p "$d/internal/i" "$d/cmd/c" "$d/tools/t" "$d/gone"
	echo 'package m' > "$d/m.go"
	echo 'package i' > "$d/internal/i/i.go"
	printf 'package main\n\nfunc main() {}\n' > "$d/cmd/c/main.go"
	printf 'package main\n\nfunc main() {}\n' > "$d/tools/t/main.go"
	echo 'package gone' > "$d/gone/gone.go"
	git -C "$d" add . && git -C "$d" commit -q -m "feat: start"
}
c() { git -C "$d" commit -q --allow-empty -m "$1" ${2:+-m "$2"}; }
t() { git -C "$d" tag -a -m "$1" "$1"; }
expect() { # name, want (pass or fail), text the output must hold
	out=$(cd "$d" && TMPDIR=$tmp/left "$script" 2>&1) && got=pass || got=fail
	if [ "$got" = "$2" ] && [[ $out == *"${3:-}"* ]]; then
		echo "ok   $1"
	else
		echo "FAIL $1: got $got, want $2${3:+ with \"$3\"}"
		echo "$out" | sed 's/^/     /'
		fail=1
	fi
}

broken='- F: removed
'
export FAKE_APIDIFF=
repo same;      t v0.1.0; c "fix: a";       expect "no incompatible change" pass
if [ "$(sort "$FAKE_LOG" | tr '\n' ' ')" = "example.com/m example.com/m/gone " ]; then
	echo "ok   only library packages"
else
	echo "FAIL only library packages: got $(tr '\n' ' ' < "$FAKE_LOG")"
	fail=1
fi
repo removed;   t v0.1.0; git -C "$d" rm -q gone/gone.go; c "fix: a"; expect "removed package" fail "example.com/m/gone: package removed"
repo notags;    c "fix: a";                  expect "no version tag" fail "no version tag"
export FAKE_APIDIFF=$broken
repo unmarked;  t v0.1.0; c "fix: a";       expect "incompatible, not marked" fail "Release-As: 0.2.0"
repo bang;      t v0.1.0; c "feat!: a";     expect "feat! alone releases a patch" fail
repo patch;     t v0.1.0; c "feat!: a" "Release-As: 0.1.1"; expect "feat! with a patch Release-As" fail
repo nobang;    t v0.1.0; c "feat: a" "Release-As: 0.2.0";  expect "Release-As with no marker" fail
repo minor;     t v0.1.0; c "feat!: a" "Release-As: 0.2.0"; expect "feat! and the next minor" pass
repo scope;     t v0.1.0; c "fix(cli)!: a"; c "docs: b" "Release-As: v0.2.0"; expect "scope! and Release-As in two commits" pass
repo footer;    t v0.1.0; c "feat: a" $'BREAKING CHANGE: F is gone.\n\nRelease-As: 0.2.0'; expect "BREAKING CHANGE footer" pass
repo footer2;   t v0.1.0; c "feat: a" $'BREAKING-CHANGE: F is gone.\nRelease-As: 0.2.0'; expect "BREAKING-CHANGE footer" pass
repo oneblock;  t v0.1.0; c "feat: a" $'BREAKING CHANGE: F is gone.\nRelease-As: 0.2.0'; expect "BREAKING CHANGE hides Release-As in its block" fail
repo prose;     t v0.1.0; c "fix: a" $'This is not a BREAKING CHANGE: it is prose.\n\nRelease-As: 0.2.0'; expect "marker in body prose" fail
repo v1minor;   t v1.2.0; c "feat!: a" "Release-As: 1.3.0"; expect "v1: a minor is not enough" fail "Release-As: 2.0.0"
repo v1major;   t v1.2.0; c "feat!: a" "Release-As: 2.0.0"; expect "v1: the next major" pass

if [ -z "$(ls "$tmp/left")" ]; then echo "ok   leaves no folder"; else echo "FAIL leaves a folder"; fail=1; fi
exit $fail

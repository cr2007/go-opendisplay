#!/usr/bin/env bash
# Tests scripts/release-version.sh in temporary repositories.
# Usage: SVU=/path/to/svu scripts/release-version_test.sh
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
script=$root/scripts/release-version.sh
export SVU=${SVU:-svu}
# Hermetic git: no user config, a fixed identity, no signing.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.invalid
tmp=$(mktemp -d)
fail=0

repo() {
	d=$tmp/$1
	git init -q -b main "$d"
	cp "$root/.svu.yml" "$d/"
	printf 'module example.com/m\n\ngo 1.27\n' > "$d/go.mod"
	git -C "$d" add . && git -C "$d" commit -q -m "feat: start"
}
c() { git -C "$d" commit -q --allow-empty -m "$1" ${2:+-m "$2"}; }
t() { git -C "$d" tag -a -m "$1" "$1"; }
expect() { # name, want ("error" for a failure)
	got=$(cd "$d" && "$script" 2>/dev/null) || got=error
	if [ "$got" = "$2" ]; then echo "ok   $1"; else echo "FAIL $1: got $got, want $2"; fail=1; fi
}

repo tagged;   t v0.0.1;                       expect "HEAD has a tag: that tag" v0.0.1
repo docs;     t v0.0.1; c "docs: a";          expect "docs after v0.0.1: patch" v0.0.2
repo feat;     t v0.0.1; c "feat: a";          expect "feat after v0.0.1: patch, not minor" v0.0.2
repo breaking; t v0.0.1; c "feat!: a";         expect "feat! after v0.0.1: patch" v0.0.2
repo patches;  t v0.0.1; c "fix: a"; t v0.0.2; c "test: b"; expect "second push: next patch" v0.0.3
repo minor;    t v0.0.3; c "feat: a" "Release-As: 0.1.0"; expect "Release-As 0.1.0" v0.1.0
repo vprefix;  t v0.0.3; c "feat: a" "Release-As: v0.1.0"; expect "Release-As v0.1.0" v0.1.0
repo two;      t v0.0.3; c "feat: a" "Release-As: 0.1.0"; c "feat: b" "Release-As: v0.1.0"; expect "two Release-As with one version" v0.1.0
repo skip;     t v0.0.3; c "docs: a" "Release-As: 0.2.0"; expect "Release-As skips a minor version" error
repo far;      t v0.9.4; c "docs: a" "Release-As: 1.999999.0"; c "feat: b" "Release-As: 0.10.0"; expect "Release-As far above the last tag" error
repo patchup;  t v0.0.3; c "docs: a" "Release-As: 0.0.9"; expect "Release-As skips patch versions" error
repo major1;   t v0.9.4; c "feat!: a" "Release-As: 1.0.0"; expect "Release-As the next major" v1.0.0
repo lower;    t v0.1.0; c "fix: a" "Release-As: 0.0.9"; expect "Release-As below the last tag" error
repo equal;    t v0.1.0; c "fix: a" "Release-As: 0.1.0"; expect "Release-As equal to the last tag" error
repo bad;      t v0.0.3; c "fix: a" "Release-As: 0.1";   expect "Release-As not X.Y.Z" error
repo pre;      t v0.0.3; c "fix: a" "Release-As: 0.1.0-rc.1"; expect "Release-As pre-release (not supported)" error
repo exists;   t v0.0.3; git -C "$d" switch -q -c side; c "fix: s"; t v0.1.0; git -C "$d" switch -q main; c "fix: a" "Release-As: 0.1.0"; expect "Release-As tag exists elsewhere" error
repo major2;   t v1.2.0; c "feat!: a" "Release-As: 2.0.0"; expect "Release-As v2 without /v2 module path" error
repo notags;   c "fix: a";                      expect "no version tag" error
repo side;     t v0.0.3; git -C "$d" switch -q -c side; c "fix: s"; t v0.0.9; git -C "$d" switch -q main; c "fix: a"; expect "tag on an unmerged branch is not the base" v0.0.4
repo prose;    t v0.0.3; c "fix: a" "The text Release-As: 9.9.9 is in prose here, not a trailer."; expect "Release-As in body prose is not a trailer" v0.0.4

exit $fail

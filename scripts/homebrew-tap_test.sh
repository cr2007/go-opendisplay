#!/usr/bin/env bash
# Tests scripts/homebrew-tap.sh against a local tap. It downloads the source
# archive of v0.16.2 from GitHub and needs gh with a token.
# Usage: scripts/homebrew-tap_test.sh
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
script=$root/scripts/homebrew-tap.sh
# Hermetic git: no user config, a fixed identity, no signing.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.invalid
tmp=$(mktemp -d)
fail=0
check() { # name, condition
	if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; fail=1; fi
}

git init -q -b main "$tmp/seed"
mkdir -p "$tmp/seed/Formula" "$tmp/run/dist/homebrew/Casks"
cat > "$tmp/seed/Formula/go-opendisplay.rb" <<'RB'
class GoOpendisplay < Formula
  url "https://github.com/cr2007/go-opendisplay/archive/refs/tags/v0.16.1.tar.gz"
  sha256 "0000000000000000000000000000000000000000000000000000000000000000"
end
RB
git -C "$tmp/seed" add . && git -C "$tmp/seed" commit -q -m seed
git clone -q --bare "$tmp/seed" "$tmp/tap.git"
echo 'cask "go-opendisplay" do' > "$tmp/run/dist/homebrew/Casks/go-opendisplay.rb"
export TAP_REPO=file://$tmp/tap.git
run() { (cd "$tmp/run" && "$script" "$@") > "$tmp/out" 2>&1; }
commits() { git -C "$tmp/tap.git" rev-list --count HEAD; }
formula() { git -C "$tmp/tap.git" show HEAD:Formula/go-opendisplay.rb; }

TAP_KEY='' run v0.16.2
check "no key: exit 0" "[ $? = 0 ]"
check "no key: tap unchanged" "[ $(commits) = 1 ]"

TAP_KEY=test run v0.16.2
check "update: exit 0" "[ $? = 0 ]"
check "update: one commit" "[ $(commits) = 2 ]"
check "update: url" "formula | grep -qF '/tags/v0.16.2.tar.gz'"
check "update: sha256" "formula | grep -qF 'c21d1f90702c44db17956172f59f7aba15912235811e117a5d9c5dd73c36d24a'"
check "update: cask" "git -C '$tmp/tap.git' cat-file -e HEAD:Casks/go-opendisplay.rb"

TAP_KEY=test run v0.16.2
check "again: exit 0, no commit" "[ $? = 0 ] && [ $(commits) = 2 ]"

git clone -q "$tmp/tap.git" "$tmp/edit"
echo 'class GoOpendisplay < Formula; end' > "$tmp/edit/Formula/go-opendisplay.rb"
git -C "$tmp/edit" commit -q -am "no url" && git -C "$tmp/edit" push -q origin HEAD
TAP_KEY=test run v0.16.2
check "formula with no url: fails" "[ $? != 0 ] && grep -q 'no url or sha256' '$tmp/out'"

exit $fail

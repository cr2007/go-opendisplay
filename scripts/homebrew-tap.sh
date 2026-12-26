#!/usr/bin/env bash
# Puts release VERSION (vX.Y.Z) into the Homebrew tap cr2007/homebrew-tap: the
# cask that GoReleaser wrote to dist/homebrew/Casks, and the formula with the
# source archive of the tag. Run it after the release is public, because both
# download from it. $TAP_KEY is the private deploy key of the tap (write
# access); with no key the script does nothing. It gets the SSH host keys of
# GitHub with gh, so gh needs a token. $TAP_REPO overrides the tap for a test.
set -euo pipefail
v=${1:?usage: homebrew-tap.sh vX.Y.Z}
cask=dist/homebrew/Casks/go-opendisplay.rb
formula=Formula/go-opendisplay.rb
if [ -z "${TAP_KEY:-}" ]; then
  echo "::notice::No HOMEBREW_TAP_KEY secret: the Homebrew tap stays at its last version."
  exit 0
fi

work=$(mktemp -d)
key=$work/key
trap 'rm -f "$key"' EXIT
(umask 077 && printf '%s\n' "$TAP_KEY" > "$key")
gh api meta --jq '.ssh_keys[] | "github.com " + .' > "$work/known_hosts"
export GIT_SSH_COMMAND="ssh -i $key -o IdentitiesOnly=yes -o UserKnownHostsFile=$work/known_hosts"
git clone -q --depth 1 "${TAP_REPO:-git@github.com:cr2007/homebrew-tap.git}" "$work/tap"

mkdir -p "$work/tap/Casks"
cp "$cask" "$work/tap/Casks/"
sum=$(curl -fsSL --retry 5 --retry-all-errors \
  "https://github.com/cr2007/go-opendisplay/archive/refs/tags/$v.tar.gz" | shasum -a 256 | cut -d' ' -f1)
sed -E -e "s|/tags/v[^/\"]+\.tar\.gz|/tags/$v.tar.gz|" -e "s|sha256 \"[0-9a-f]{64}\"|sha256 \"$sum\"|" \
  "$work/tap/$formula" > "$work/formula.rb"
mv "$work/formula.rb" "$work/tap/$formula"
if ! grep -qF "sha256 \"$sum\"" "$work/tap/$formula" || ! grep -qF "/tags/$v.tar.gz" "$work/tap/$formula"; then
  echo "homebrew-tap: $formula has no url or sha256 line to update" >&2
  exit 1
fi

cd "$work/tap"
git add Casks/go-opendisplay.rb "$formula"
if git diff --cached --quiet; then
  echo "The tap has $v already."
  exit 0
fi
git -c user.name="github-actions[bot]" -c user.email="41898282+github-actions[bot]@users.noreply.github.com" \
  commit -q -m "go-opendisplay ${v#v}"
git push -q origin HEAD
echo "The tap has $v now."

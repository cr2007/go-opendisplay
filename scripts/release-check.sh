#!/usr/bin/env bash
# Checks the files of the release V before it becomes public, because a public version stays for
# good: the checksums, each archive, the program for this system, and the draft on GitHub.
# Prints one line for each fault and then fails. Works with bash 3.2 and the BSD tools of macOS.
# Usage: V=vX.Y.Z SHA=<full commit> scripts/release-check.sh [folder of GoReleaser, else dist]
# Needs go, shasum, tar, unzip, and gh with a token that can see the draft.
set -euo pipefail
export LC_ALL=C
cd "${1:-dist}"
tmp=$(mktemp -d)
fail=0
fault() { echo "::error::release-check: $*"; fail=1; }
# differ prints the files whose line "checksum  name" is not the same in the two lists.
differ() { comm -3 <(sort <<< "$1") <(sort <<< "$2") | awk '{ print $2 }' | sort -u | xargs; }

archives=$(printf "opendisplay_${V#v}_%s " {darwin,linux}_{amd64,arm64}.tar.gz windows_{amd64,arm64}.zip)
# shellcheck disable=SC2086 # a list of names
sums=$(shasum -a 256 checksums.txt $archives) || { fault "checksums.txt or an archive of $V is missing"; exit 1; }
wrong=$(differ "$(sed 1d <<< "$sums")" "$(cat checksums.txt)")
[ -z "$wrong" ] || fault "checksums.txt is wrong for $wrong"

host=$(go env GOHOSTOS)_$(go env GOHOSTARCH)
ran=false
for f in $archives; do
	d=$tmp/$f
	mkdir "$d"
	target=${f#opendisplay_*_}
	target=${target%%.*}
	case $f in
	*.zip) program=opendisplay.exe; unzip -q "$f" -d "$d" ;;
	*) program=opendisplay; tar -xzf "$f" -C "$d" ;;
	esac || { fault "$f does not unpack"; continue; }
	holds=$(ls -A "$d" | xargs)
	if [ "$holds" != "LICENSE README.md $program" ]; then
		fault "$f holds \"$holds\", not \"LICENSE README.md $program\""
		continue
	fi
	built=$(go version -m "$d/$program" | awk '$1 == "build" && $2 ~ /^(GOOS|GOARCH|vcs\.revision|vcs\.modified)=/ { print $2 }' | sort | xargs) || true
	want="GOARCH=${target#*_} GOOS=${target%_*} vcs.modified=false vcs.revision=$SHA"
	[ "$built" = "$want" ] || fault "$f: the program has \"$built\", not \"$want\""
	if [ "$target" = "$host" ]; then
		ran=true
		version=$("$d/$program" version -short) || version="$version, exit code $?"
		[ "$version" = "$V" ] || fault "$f: the program prints \"$version\", not \"$V\""
	fi
done
[ $ran = true ] || fault "no archive is for this system ($host), so no program ran"

draft=$(gh release view "$V" --json tagName,targetCommitish,isDraft,assets --jq '"\(.tagName) \(.targetCommitish) draft=\(.isDraft)",
	(.assets[] | "\(.digest // "" | ltrimstr("sha256:"))  \(.name)")') || { fault "GitHub shows no release $V"; exit 1; }
release=$(sed 1q <<< "$draft")
files=$(sed 1d <<< "$draft")
[ "$release" = "$V $SHA draft=true" ] || fault "the release on GitHub is \"$release\", not \"$V $SHA draft=true\""
# A file has no digest: download the files and make the checksums here.
if grep -q '^ ' <<< "$files"; then
	gh release download "$V" -D "$tmp/draft" || { fault "the release on GitHub does not download"; exit 1; }
	files=$(cd "$tmp/draft" && shasum -a 256 -- *)
fi
wrong=$(differ "$sums" "$files")
[ -z "$wrong" ] || fault "the files on GitHub are not the local files: $wrong"
exit $fail

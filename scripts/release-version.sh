#!/usr/bin/env bash
# Prints the version tag to release at HEAD. Each push to main is a release:
#   - HEAD has a version tag already: that tag (a rerun releases it again).
#   - A commit since the last tag has the trailer "Release-As: X.Y.Z": vX.Y.Z,
#     the highest one if there are several.
#   - Else the next patch version, whatever the commit types are.
# Needs svu ($SVU, else svu on PATH) and the full history with the tags
# (actions/checkout fetch-depth: 0). Fails when no version tag is reachable.
set -euo pipefail
svu=${SVU:-svu}
release='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
die() { echo "release-version: $*" >&2; exit 1; }

here=$(git tag --points-at HEAD --list 'v*.*.*' | grep -E "$release" | sort -V | tail -n 1 || true)
if [ -n "$here" ]; then
	echo "$here"
	exit 0
fi

last=$("$svu" current) || die "no version tag is reachable from HEAD"
want=$(git log --format='%(trailers:key=Release-As,valueonly,separator=%x0A)' "$last..HEAD" |
	sed -e 's/[[:space:]]//g' -e '/^$/d' -e 's/^v*/v/' | sort -V | tail -n 1)
if [ -z "$want" ]; then
	"$svu" patch
	exit 0
fi

[[ $want =~ $release ]] || die "Release-As $want is not X.Y.Z (pre-releases are not supported)"
[ "$(printf '%s\n%s\n' "$last" "$want" | sort -V | tail -n 1)" = "$want" ] && [ "$want" != "$last" ] ||
	die "Release-As $want is not above the last tag $last"
git rev-parse -q --verify "refs/tags/$want" >/dev/null && die "tag $want exists already"
major=${BASH_REMATCH[1]}
if [ "$major" -ge 2 ]; then
	mod=$(awk '$1 == "module" { print $2; exit }' go.mod)
	[ "${mod##*/}" = "v$major" ] || die "$want needs the module path to end in /v$major (go.mod: $mod)"
fi
echo "$want"

#!/usr/bin/env bash
# Fails when the exported API of a library package (all packages but internal,
# cmd and tools) changed in an incompatible way since the last version tag, and
# the commits since that tag do not make a breaking release. That needs both:
#   - a commit marked as breaking: "type!:" or "type(scope)!:" in the subject,
#     or a "BREAKING CHANGE:" or "BREAKING-CHANGE:" footer line;
#   - a Release-As trailer at the next minor version (v0.y.z) or the next major
#     version (v1 and later). Else release-version.sh releases a patch.
# Runs in the repository of the current folder. Needs apidiff ($APIDIFF, else
# apidiff on PATH), go, and the full history with the tags.
set -euo pipefail
apidiff=${APIDIFF:-apidiff}
die() { echo "apidiff: $*" >&2; exit 1; }
cd "$(git rev-parse --show-toplevel)"
# The last tag as "svu current" finds it with .svu.yml: the base of release-version.sh.
tags=$(git -c versionsort.suffix=- tag --merged HEAD --sort=-version:refname --list 'v*.*.*')
last=${tags%%$'\n'*}
[ -n "$last" ] || die "no version tag is reachable from HEAD"
tmp=$(mktemp -d)
trap 'find "$tmp" -delete' EXIT

# Compare each library package of the last tag with HEAD. A package that HEAD
# does not have is removed: an incompatible change.
git archive --prefix=old/ "$last" | tar -x -C "$tmp"
old=$(cd "$tmp/old" && go list ./...)
now=$(go list ./...)
for pkg in $(grep -Ev '/(internal|cmd|tools)(/|$)' <<< "$old"); do
	(cd "$tmp/old" && "$apidiff" -w "$tmp/export" "$pkg")
	if grep -Fqx "$pkg" <<< "$now"; then
		"$apidiff" -incompatible "$tmp/export" "$pkg" | sed "s|^|$pkg: |" >> "$tmp/changes"
	else
		echo "$pkg: package removed" >> "$tmp/changes"
	fi
done
if [ ! -s "$tmp/changes" ]; then
	echo "apidiff: no incompatible change since $last"
	exit 0
fi
cat "$tmp/changes"

# The same trailer parse as release-version.sh, so the check sees the release
# it makes: change both together. The subject rule is the "Breaking changes"
# group of .goreleaser.yaml.
want=$(git log --format='%(trailers:key=Release-As,valueonly,separator=%x0A)' "$last..HEAD" |
	sed -e 's/[[:space:]]//g' -e '/^$/d' -e 's/^v*//' | sort -V | tail -n 1)
IFS=. read -r major minor _ <<< "${last#v}"
need=$((major + 1)).0.0
[ "$major" = 0 ] && need=0.$((minor + 1)).0
subjects=$(git log --format=%s "$last..HEAD")
bodies=$(git log --format=%b "$last..HEAD")
marked=no
grep -Eq '^[[:alnum:]_]+(\([^)]*\))?!:' <<< "$subjects" && marked=yes
grep -Eq '^BREAKING[ -]CHANGE: ' <<< "$bodies" && marked=yes
bumped=no
[ -n "$want" ] && printf '%s\n%s\n' "$need" "$want" | sort -VC && bumped=yes
[ "$marked$bumped" = yesyes ] || die "the API changed in an incompatible way since $last (above). Make the change compatible, or mark a commit as breaking (\"feat!:\" or a BREAKING-CHANGE footer) and add the trailer \"Release-As: $need\" (marked: $marked, release at $need or above: $bumped)"
echo "apidiff: the changes above go out as the breaking release v$want"

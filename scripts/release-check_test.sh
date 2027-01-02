#!/usr/bin/env bash
# Tests scripts/release-check.sh with fake gh and go commands and small archives of v1.2.3.
# A fake program is a shell script that prints its version and holds its build settings in comments.
# Usage: scripts/release-check_test.sh (needs jq and zip)
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
fail=0
mkdir "$tmp/bin"
cat > "$tmp/bin/gh" <<'GH'
#!/usr/bin/env bash
case "$*" in
	"release view v1.2.3 "*) [ -n "$FAKE_DRAFT" ] && jq -r "${@: -1}" <<< "$FAKE_DRAFT" ;;
	"release download v1.2.3 -D "*) [ -z "${NO_DOWNLOAD:-}" ] && mkdir -p "$5" && cp ../github/* "$5" ;;
	*) echo "unexpected: gh $*" >&2; exit 1 ;;
esac
GH
cat > "$tmp/bin/go" <<'GO'
#!/usr/bin/env bash
case "$*" in
	"env GOHOSTOS") echo darwin ;;
	"env GOHOSTARCH") echo "${FAKE_ARCH:-arm64}" ;;
	"version -m "*) sed -n 's/^#	/	/p' "$3" ;;
	*) echo "unexpected: go $*" >&2; exit 1 ;;
esac
GO
chmod +x "$tmp/bin/gh" "$tmp/bin/go"
export PATH=$tmp/bin:$PATH V=v1.2.3 SHA=0123456789abcdef0123456789abcdef01234567 FAKE_DRAFT

# pack makes the archive of one target in the current folder. EDIT (sed) changes the program of the
# target ONLY, and LACKS is a file that its archive does not get.
pack() { # os, arch
	local p=../$1_$2 program=opendisplay edit='' lacks=''
	if [ "$1" = windows ]; then program=opendisplay.exe; fi
	if [ "$1_$2" = "${ONLY:-}" ]; then edit=${EDIT:-} lacks=${LACKS:-}; fi
	mkdir "$p"
	touch "$p/README.md" "$p/LICENSE"
	printf '#!/bin/sh\n#\tbuild\tGOARCH=%s\n#\tbuild\tGOOS=%s\n#\tbuild\tvcs.revision=%s\n#\tbuild\tvcs.modified=false\n[ "$*" = "version -short" ] && echo v1.2.3\n' \
		"$2" "$1" "$SHA" | sed "$edit" > "$p/$program"
	chmod +x "$p/$program"
	if [ -n "$lacks" ]; then rm "$p/$lacks"; fi
	if [ "$1" = windows ]; then
		(cd "$p" && zip -q "$OLDPWD/opendisplay_1.2.3_$1_$2.zip" ./*)
	else
		tar -czf "opendisplay_1.2.3_$1_$2.tar.gz" -C "$p" $(ls "$p")
	fi
}
# expect makes a release, lets LOCAL (shell) change it before the upload, UPLOADED (shell) after the
# upload, and DRAFT (jq) change the answer of GitHub, and then runs the script.
n=0
expect() { # name, text of the only fault ("" for a pass)
	n=$((n + 1))
	mkdir -p "$tmp/$n/dist" "$tmp/$n/github"
	cd "$tmp/$n/dist" || exit 1
	for os in linux windows darwin; do pack $os amd64; pack $os arm64; done
	shasum -a 256 opendisplay_* > checksums.txt
	eval "${LOCAL:-}"
	cp ./* ../github
	(cd ../github && eval "${UPLOADED:-}")
	FAKE_DRAFT=$(cd ../github && shasum -a 256 ./* | jq -R 'split("  ./") | {name: .[1], digest: "sha256:\(.[0])"}' |
		jq -s --arg sha "$SHA" '{tagName: "v1.2.3", targetCommitish: $sha, isDraft: true, assets: .}' | jq "${DRAFT:-.}")
	"$root/scripts/release-check.sh" "$PWD" > "$tmp/out" 2>&1
	code=$?
	faults=$(grep '^::error::' "$tmp/out")
	if [ -z "$2" ]; then
		[ $code = 0 ] && [ ! -s "$tmp/out" ]
	else
		[ $code = 1 ] && [[ $faults == *"$2"* ]] && [ "$(wc -l <<< "$faults")" -eq 1 ]
	fi && echo "ok   $1" || { echo "FAIL $1: exit code $code"; sed 's/^/     /' "$tmp/out"; fail=1; }
}
a=opendisplay_1.2.3
edit() { sed "$1" checksums.txt > ../new; mv ../new checksums.txt; }

expect "a good release" ""
LOCAL="rm ${a}_linux_arm64.tar.gz" expect "no archive for a target" "is missing"
LOCAL="edit /linux_arm64/d" expect "checksums.txt lacks an archive" "checksums.txt is wrong for ${a}_linux_arm64.tar.gz"
LOCAL="echo abc '' ${a}_linux_386.tar.gz >> checksums.txt" expect "checksums.txt has one more archive" "checksums.txt is wrong for ${a}_linux_386.tar.gz"
LOCAL="edit '/linux_arm64/s/^......../00000000/'" expect "a wrong checksum" "checksums.txt is wrong for ${a}_linux_arm64.tar.gz"
LOCAL="echo x > ${a}_linux_arm64.tar.gz; shasum -a 256 opendisplay_* > checksums.txt" expect "a broken archive" "${a}_linux_arm64.tar.gz does not unpack"
ONLY=linux_arm64 LACKS=opendisplay expect "an archive with no program" "${a}_linux_arm64.tar.gz holds \"LICENSE README.md\""
ONLY=windows_amd64 LACKS=LICENSE expect "an archive with no LICENSE" "${a}_windows_amd64.zip holds \"README.md opendisplay.exe\""
ONLY=linux_arm64 LACKS=README.md expect "an archive with no README.md" "${a}_linux_arm64.tar.gz holds \"LICENSE opendisplay\""
ONLY=linux_arm64 EDIT=s/GOOS=linux/GOOS=freebsd/ expect "a program for another system" "${a}_linux_arm64.tar.gz: the program has \"GOARCH=arm64 GOOS=freebsd "
ONLY=windows_arm64 EDIT=s/GOARCH=arm64/GOARCH=amd64/ expect "a program for another CPU" "${a}_windows_arm64.zip: the program has \"GOARCH=amd64 GOOS=windows "
ONLY=linux_arm64 EDIT=s/revision=0123/revision=3210/ expect "a program of another commit" "${a}_linux_arm64.tar.gz: the program has "
ONLY=linux_arm64 EDIT=s/modified=false/modified=true/ expect "a changed source tree" "vcs.modified=true"
ONLY=linux_arm64 EDIT='/^#	/d' expect "a program with no build settings" "${a}_linux_arm64.tar.gz: the program has \"\""
ONLY=darwin_arm64 EDIT=s/v1.2.3/1.2.3/ expect "a program that prints another version" "${a}_darwin_arm64.tar.gz: the program prints \"1.2.3\", not \"v1.2.3\""
ONLY=darwin_arm64 EDIT='$s/$/; exit 3/' expect "a program that fails" "prints \"v1.2.3, exit code 3\""
FAKE_ARCH=riscv64 expect "no program for this system" "no program ran"
DRAFT='empty' expect "no draft" "no release v1.2.3"
DRAFT='.tagName = "v1.2.2"' expect "a draft with another tag" "the release on GitHub is \"v1.2.2 $SHA draft=true\""
DRAFT='.targetCommitish = "main"' expect "a draft with another commit" "the release on GitHub is \"v1.2.3 main draft=true\""
DRAFT='.isDraft = false' expect "a public release" "the release on GitHub is \"v1.2.3 $SHA draft=false\""
UPLOADED="echo x >> ${a}_linux_arm64.tar.gz" expect "another file on GitHub" "not the local files: ${a}_linux_arm64.tar.gz"
UPLOADED="rm checksums.txt" expect "a file that GitHub lacks" "not the local files: checksums.txt"
UPLOADED="touch more.txt" expect "one more file on GitHub" "not the local files: more.txt"
DRAFT='.assets[2].digest = null' expect "no digest: the file is right" ""
NO_DOWNLOAD=1 DRAFT='.assets[2].digest = null' expect "no digest and no download" "does not download"
DRAFT='.assets[].digest = null' UPLOADED="echo x >> ${a}_linux_arm64.tar.gz" expect "no digest: the file is wrong" "not the local files: ${a}_linux_arm64.tar.gz"
exit $fail

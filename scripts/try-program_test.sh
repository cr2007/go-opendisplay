#!/usr/bin/env bash
# Tests scripts/try-program.sh with small archives. The program in them is a shell script.
# Usage: scripts/try-program_test.sh (needs zip)
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
cd "$tmp" || exit 1
fail=0
cat > good <<GOOD
#!/usr/bin/env bash
case "\$*" in
	"version -short") printf 'v1.2.3\r\n' ;;
	help) ;;
	"render-demo "*) cp "$root/cmd/opendisplay/demo/light.png" "\$2" ;;
	scan) echo "no adapter" >&2; exit 1 ;;
esac
GOOD

expect() { # name, sed for the program, text of the fault ("" for a pass)
	local got=0
	sed "$2" good > opendisplay
	chmod +x opendisplay
	cp opendisplay opendisplay.exe
	touch LICENSE
	tar -czf a.tar.gz LICENSE opendisplay
	rm -f a.zip
	zip -q a.zip LICENSE opendisplay.exe
	for archive in a.tar.gz a.zip; do
		"$root/scripts/try-program.sh" $archive v1.2.3 > out 2>&1
		got=$?
		if [ $got != $([ -z "$3" ]; echo $?) ] || ! grep -qF -- "$3" out; then
			echo "FAIL $1, $archive: exit code $got"; sed 's/^/     /' out; fail=1
		else
			echo "ok   $1, $archive"
		fi
	done
}
expect "a good program" "" ""
expect "a program that does not start" '2i exit 139' "does not start"
expect "a wrong version" 's/v1.2.3/v1.2.2/' 'prints "v1.2.2", not "v1.2.3"'
expect "help that fails" 's/help) ;;/help) exit 1 ;;/' "help fails"
expect "a wrong picture" 's/light.png/dark.png/' "writes a wrong picture"
expect "a scan that crashes" 's/exit 1 ;;/exit 2 ;;/' "scan ends with exit code 2"
exit $fail

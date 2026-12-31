#!/usr/bin/env bash
# Tests scripts/ci-alert.sh with a fake gh command.
# Usage: scripts/ci-alert_test.sh
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
fail=0
cat > "$tmp/gh" <<'GH'
#!/usr/bin/env bash
case "$*" in
	*/attempts/*/jobs*) printf '%s' "$FAKE_JOBS" ;;
	*/logs) printf '%s\n' "$FAKE_LOG" ;;
	*"status=success"*) echo aaaaaaa ;;
	*/compare/aaaaaaa...bbbbbbb*) echo ccccccc ;;
	"issue list"*) printf '%s' "$FAKE_OPEN" ;;
	"issue "*) echo "$*" >> "$FAKE_DONE"; cat >> "$FAKE_DONE" ;;
	"label create"*) ;;
	*) echo "unexpected: gh $*" >&2; exit 1 ;;
esac
GH
chmod +x "$tmp/gh"
export PATH=$tmp:$PATH FAKE_DONE=$tmp/done REPO=o/r RUN=7 ATTEMPT=1 SHA=bbbbbbb NAME=test URL=https://example.com/7

expect() { # name, text that gh got ("" for no write), text that it must not get
	: > "$FAKE_DONE"
	"$root/scripts/ci-alert.sh" > "$tmp/out" 2>&1 || { echo "FAIL $1: exit code $?"; cat "$tmp/out"; fail=1; return; }
	got=$(cat "$FAKE_DONE")
	if { [ -n "$2" ] && [[ $got != *"$2"* ]]; } || { [ -z "$2" ] && [ -n "$got" ]; } || { [ -n "${3:-}" ] && [[ $got == *"$3"* ]]; }; then
		echo "FAIL $1:"; sed 's/^/     /' <<< "$got"; fail=1
	else
		echo "ok   $1"
	fi
}
export CONCLUSION=failure FAKE_OPEN='' FAKE_JOBS=$'11\ttest (windows-latest)\n' FAKE_LOG=$'2026-12-31T19:09:17.95Z ok  \tm/a\n2026-12-31T19:09:18.95Z --- FAIL: TestX (0.10s)\n2026-12-31T19:09:18.96Z     x_test.go:5: got 1```\n2026-12-31T19:09:19.95Z FAIL\tm/b\t0.2s'
expect "a new issue" "issue create"
expect "the failed job" "test (windows-latest)"
expect "the failed test, with no time stamp" $'\n--- FAIL: TestX (0.10s)'
expect "the message of the test" "x_test.go:5: got 1"
expect "no line that passed" "issue create" "m/a"
expect "a log cannot end the code block" "issue create" 'got 1```'
expect "the last good and the first bad commit" "Last commit that passed: aaaaaaa. First commit after it: ccccccc."
FAKE_OPEN=5 expect "a comment on the open issue" "issue comment 5"
FAKE_JOBS='' expect "no failed job, for example no runner" ""
CONCLUSION=success expect "a pass with no open issue" ""
CONCLUSION=success FAKE_OPEN=5 expect "a pass closes the issue" "issue close 5"
exit $fail

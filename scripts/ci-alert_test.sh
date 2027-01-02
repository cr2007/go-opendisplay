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
	*/attempts/*/jobs*) jq -r "${@: -1}" <<< "{\"jobs\":[$FAKE_JOBS]}" ;;
	*/logs) printf '%s\n' "$FAKE_LOG" ;;
	*"status=success"*) jq -r "${@: -1}" <<< "{\"workflow_runs\":[$FAKE_RUNS]}" ;;
	*/compare/aaaaaaa...bbbbbbb*) echo ccccccc ;;
	*/compare/bbbbbbb...bbbbbbb*) echo ;;
	"issue list"*) printf '%s' "$FAKE_OPEN" ;;
	"issue "*) echo "$*" >> "$FAKE_DONE"; cat >> "$FAKE_DONE" ;;
	"label create"*) ;;
	*) echo "unexpected: gh $*" >&2; exit 1 ;;
esac
GH
chmod +x "$tmp/gh"
export PATH=$tmp:$PATH FAKE_DONE=$tmp/done REPO=o/r EVENT=push RUN=7 ATTEMPT=1 SHA=bbbbbbb NAME=test URL=https://example.com/7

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
job() { printf '{"id":%s,"name":"%s","conclusion":"%s","steps":[%s]}' "$@"; }
export FAKE_RUNS='{"event":"pull_request","head_sha":"fffffff"},{"event":"push","head_sha":"aaaaaaa"}'
export CONCLUSION=failure FAKE_OPEN='' FAKE_JOBS; FAKE_JOBS=$(job 11 "test (windows-latest)" failure 1),$(job 12 gate failure 1),$(job 13 static success 1),$(job 14 emulated skipped)
export FAKE_LOG=$'2026-12-31T19:09:17.95Z ok  \tm/a\n2026-12-31T19:09:18.95Z --- FAIL: TestX (0.10s)\n2026-12-31T19:09:18.96Z     x_test.go:5: got 1```\n2026-12-31T19:09:19.95Z FAIL\tm/b\t0.2s'
expect "a new issue" "issue create"
expect "the failed job" "test (windows-latest)"
expect "the failed test, with no time stamp" $'\n--- FAIL: TestX (0.10s)'
expect "the message of the test" "x_test.go:5: got 1"
expect "no line that passed" "issue create" "m/a"
FAKE_LOG=$'2026-12-31T19:09:17.95Z go test says ok, but a test failed or the package gave no test result:\n2026-12-31T19:09:17.95Z m/quiet' expect "a package with no result" $'\nm/quiet'
expect "a log cannot end the code block" "issue create" 'got 1```'
expect "the last good and the first bad commit" "Last commit that passed: aaaaaaa. First commit after it: ccccccc."
FAKE_OPEN=5 expect "a comment on the open issue" "issue comment 5"
expect "not the gate, which only repeats it" "issue create" "### gate"
FAKE_JOBS=$(job 11 "test (macos-latest)" cancelled ""),$(job 12 gate failure 1) expect "a job that got no runner" ""
ATTEMPT=3 FAKE_JOBS=$(job 11 "test (macos-latest)" cancelled ""),$(job 12 gate failure 1) expect "no runner in the last attempt" "GitHub gave this job no runner" "TestX"
FAKE_JOBS=$(job 11 "static" timed_out 1) expect "a job that timed out" "### static"
FAKE_JOBS=$(job 11 "emulated" cancelled 1),$(job 12 gate failure 1) expect "a job that reached its time limit" "### emulated"
EVENT=workflow_dispatch FAKE_RUNS='{"event":"push","head_sha":"bbbbbbb"}' expect "a commit that passed before" "Last commit that passed: bbbbbbb." "First commit"
CONCLUSION=success expect "a pass with no open issue" ""
CONCLUSION=success FAKE_OPEN=5 expect "a pass closes the issue" "issue close 5"
CONCLUSION=success FAKE_OPEN=5 EVENT=workflow_dispatch expect "a weekly pass makes no release, so the issue stays" ""
FAKE_LOG=$'2026-12-31T19:09:18.95Z --- FAIL: FuzzX (0.10s)\n2026-12-31T19:09:19.95Z ##[error]a/testdata/fuzz/FuzzX/1f: []byte("0")' NAME=fuzz EVENT=schedule expect "the input of a fuzz run" 'FuzzX/1f: []byte("0")' "First commit after it"
NAME=fuzz EVENT=schedule CONCLUSION=success FAKE_OPEN=5 expect "a night that passes leaves the issue open" ""
exit $fail

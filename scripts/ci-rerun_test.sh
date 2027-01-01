#!/usr/bin/env bash
# Tests scripts/ci-rerun.sh with a fake gh command.
# Usage: scripts/ci-rerun_test.sh
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
fail=0
cat > "$tmp/gh" <<'GH'
#!/usr/bin/env bash
case "$*" in
	*/actions/runs/7/jobs*) jq -r "${@: -1}" <<< "{\"jobs\":[$FAKE_JOBS]}" ;;
	*/branches/b*) [ -n "$FAKE_TIP" ] && echo "$FAKE_TIP" ;;
	"run rerun 7 --failed"*) echo rerun >> "$FAKE_DONE" ;;
	*) echo "unexpected: gh $*" >&2; exit 1 ;;
esac
GH
chmod +x "$tmp/gh"
export PATH=$tmp:$PATH FAKE_DONE=$tmp/done REPO=o/r RUN=7 SHA=bbbbbbb BRANCH=b FAKE_TIP=bbbbbbb FAKE_JOBS

expect() { # name, "rerun" or ""
	: > "$FAKE_DONE"
	"$root/scripts/ci-rerun.sh" > "$tmp/out" 2>&1 || { echo "FAIL $1: exit code $?"; cat "$tmp/out"; fail=1; return; }
	if [ "$(cat "$FAKE_DONE")" = "$2" ]; then echo "ok   $1"; else echo "FAIL $1"; cat "$tmp/out"; fail=1; fi
}
job() { printf '{"name":"%s","conclusion":"%s","steps":[%s]}' "$@"; }
gate=$(job gate failure 1)
lost=$(job "test (macos-latest)" cancelled "")
FAKE_JOBS=$lost,$gate expect "a job that got no runner" rerun
FAKE_JOBS=$lost FAKE_TIP=ccccccc expect "the branch moved on" ""
FAKE_JOBS=$lost FAKE_TIP='' expect "the branch is gone" ""
FAKE_JOBS=$lost,$gate,$(job "race (cli)" failure 1) expect "a test failed too, and a repeat could hide it" ""
FAKE_JOBS=$lost,$gate,$(job emulated cancelled 1) expect "a job reached its time limit too" ""
FAKE_JOBS=$lost,$gate,$(job static timed_out 1) expect "a job timed out too" ""
FAKE_JOBS=$(job "race (cli)" failure 1),$gate expect "only a failed test" ""
exit $fail

#!/usr/bin/env bash
# A B B A series of `odbench e2e` for two builds. It draws on the panel.
#
# Usage: OPENDISPLAY_DEVICE=MAC tools/bench/run_p95.sh ODBENCH_A ODBENCH_B [BLOCKS] >runs.jsonl
# One block is A B B A, so each version gets 2 x BLOCKS runs. The default is 100 blocks.
set -u

A="${1:?first odbench binary}" B="${2:?second odbench binary}" BLOCKS="${3:-100}"
: "${OPENDISPLAY_DEVICE:?set OPENDISPLAY_DEVICE}"
IMG="$(cd "$(dirname "$0")/../.." && pwd)/testdata/bench/photo.png"

# The lock stays held for the whole series.
exec 9>"${DEVICE_LOCK:-${XDG_RUNTIME_DIR:-/run/user/$UID}/opendisplay-device.lock}"
flock 9

run() {  # VERSION BINARY RUN
  local start line rc
  start="$(date -u +%FT%T.%NZ)"
  # stderr is dropped: the JSON line holds the masked error.
  line="$("$2" e2e -version "$1" -run "$3" -image "$IMG" 2>/dev/null)"
  rc=$?
  # A crash or a kill gives no line. The attempt must still count.
  [ -n "$line" ] || line="$(printf '{"kind":"e2e","version":"%s","run":%d,"start":"%s","total":0,"error":"no output, exit %d"}' "$1" "$3" "$start" "$rc")"
  printf '%s\n' "$line"
  echo "run $3 $1 exit $rc" >&2
}

n=0
for _ in $(seq 1 "$BLOCKS"); do
  for v in A B B A; do
    n=$((n + 1))
    sleep 3
    if [ "$v" = A ]; then run A "$A" "$n"; else run B "$B" "$n"; fi
  done
done

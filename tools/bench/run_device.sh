#!/usr/bin/env bash
# Alternating Go vs Python device series. Every step holds the device lock.
#
# Usage: SCRATCH=DIR OPENDISPLAY_DEVICE=MAC tools/bench/run_device.sh [ROUNDS]   (default 10)
#
# Per round, three kinds of step run, each as Go then Python (odd rounds) or Python then Go (even rounds):
#   lib     library harnesses: odbench device, bench_py.py device
#   upload  CLI upload of testdata/bench/photo.png (fit cover, dither burkes)
#   info    CLI info
# Optional: KINDS="lib upload info" picks kinds; SERIES_DIR picks the output folder; DEVICE_LOCK picks the lock.
#
# Output in bench-results/series/:
#   index.jsonl    one line per step with exit code and /usr/bin/time numbers
#   lib_go.jsonl, lib_py.jsonl   the harness JSON lines
#   battery_before.txt, battery_after.txt   advertised battery in mV
# CLI output is never stored: it names the device, and the Python CLI takes the key as an argument.
set -u

ROUNDS="${1:-10}"
: "${OPENDISPLAY_DEVICE:?set OPENDISPLAY_DEVICE}"
: "${SCRATCH:?set SCRATCH to a scratch folder}"
REPO="$(cd "$(dirname "$0")/../.." && pwd)"
LOCK="${DEVICE_LOCK:-${XDG_RUNTIME_DIR:-/run/user/$UID}/opendisplay-device.lock}"
OUT="${SERIES_DIR:-$REPO/bench-results/series}"
KINDS="${KINDS:-lib upload info}"
IMG="$REPO/testdata/bench/photo.png"
MAC_PLAIN="${OPENDISPLAY_DEVICE//:/}"
KEYFILE="$HOME/.config/go-opendisplay/keys/$(printf %s "$MAC_PLAIN" | tr a-f A-F).key"
PYCLI="$(uv tool dir)/py-opendisplay/bin/opendisplay"
TIMEFMT='%e %U %S %M %F %R %c %w'

[ -e "$OUT/index.jsonl" ] && { echo "series exists in $OUT; move it first" >&2; exit 1; }
[ -r "$KEYFILE" ] || { echo "key file missing" >&2; exit 1; }
mkdir -p "$OUT"

(cd "$REPO" && go build -o "$SCRATCH/od" ./cmd/opendisplay && go build -o "$SCRATCH/odbench" ./tools/bench/odbench) || exit 1
KEY="$(tr -d '[:space:]' < "$KEYFILE")"   # shell variable only; never printed or stored

# step ROUND KIND IMPL KEEP CMD...   KEEP=1 stores stdout as harness JSON.
step() {
  local r=$1 kind=$2 impl=$3 keep=$4; shift 4
  local base="$OUT/r$(printf %02d "$r")_${kind}_${impl}" order=$ORDER start rc
  start="$(date -u +%FT%TZ)"
  if [ "$keep" = 1 ]; then
    flock "$LOCK" /usr/bin/time -f "$TIMEFMT" -o "$base.time" "$@" >"$base.out" 2>"$base.err"
  else
    flock "$LOCK" /usr/bin/time -f "$TIMEFMT" -o "$base.time" "$@" >/dev/null 2>&1
  fi
  rc=$?
  local e u s m F R c w
  read -r e u s m F R c w < <(tail -n 1 "$base.time")
  printf '{"round":%d,"order":"%s","kind":"%s","impl":"%s","rc":%d,"start":"%s","wall_s":%s,"user_s":%s,"sys_s":%s,"maxrss_kb":%s,"majflt":%s,"minflt":%s,"invol_cs":%s,"vol_cs":%s}\n' \
    "$r" "$order" "$kind" "$impl" "$rc" "$start" "${e:-null}" "${u:-null}" "${s:-null}" "${m:-null}" "${F:-null}" "${R:-null}" "${c:-null}" "${w:-null}" >>"$OUT/index.jsonl"
  if [ "$keep" = 1 ]; then
    cat "$base.out" >>"$OUT/lib_${impl}.jsonl"
    if [ "$rc" -ne 0 ]; then   # keep a scrubbed, short error line
      head -c 300 "$base.err" | sed -E "s/${OPENDISPLAY_DEVICE}/<dev>/Ig; s/${MAC_PLAIN}/<dev>/Ig" >"$base.errmsg"
      printf '{"impl":"%s","kind":"device","run":%d,"error":"%s"}\n' "$impl" "$r" \
        "$(tr -d '"\\\n' <"$base.errmsg")" >>"$OUT/lib_${impl}.jsonl"
    fi
    rm -f "$base.out" "$base.err" "$base.errmsg"
  fi
  rm -f "$base.time"
}

battery() {
  flock "$LOCK" "$SCRATCH/od" scan -t 8s 2>&1 | grep -iF "$OPENDISPLAY_DEVICE" | grep -o '[0-9]* mV' | head -n 1 | tr -dc 0-9 >"$OUT/battery_$1.txt"
  echo >>"$OUT/battery_$1.txt"
}

# The Python CLI takes the key only as --key, so ps and /proc/<pid>/cmdline show it during these steps.
run_kind() {  # ROUND KIND IMPL
  case "$2/$3" in
    lib/go) step "$1" lib go 1 "$SCRATCH/odbench" device --run "$1" --image "$IMG" ;;
    lib/py) step "$1" lib py 1 uv run --frozen --project "$REPO/tools/oracle" "$REPO/tools/bench/bench_py.py" device --run "$1" --image "$IMG" ;;
    upload/go) step "$1" upload go 0 "$SCRATCH/od" upload -d "$OPENDISPLAY_DEVICE" -fit cover -dither burkes "$IMG" ;;
    upload/py) step "$1" upload py 0 "$PYCLI" upload --device "$OPENDISPLAY_DEVICE" --key "$KEY" --fit cover --dither-mode burkes "$IMG" ;;
    info/go) step "$1" info go 0 "$SCRATCH/od" info -d "$OPENDISPLAY_DEVICE" ;;
    info/py) step "$1" info py 0 "$PYCLI" info --device "$OPENDISPLAY_DEVICE" --key "$KEY" ;;
  esac
}

STARTED="$(date -u +%FT%TZ)"
battery before
for r in $(seq 1 "$ROUNDS"); do
  if [ $((r % 2)) -eq 1 ]; then ORDER="go,py"; impls="go py"; else ORDER="py,go"; impls="py go"; fi
  for kind in $KINDS; do
    for impl in $impls; do
      echo "round $r $kind $impl" >&2
      sleep 3
      run_kind "$r" "$kind" "$impl"
    done
  done
done
sleep 3
battery after
printf '{"rounds":%d,"started":"%s","finished":"%s"}\n' "$ROUNDS" "$STARTED" "$(date -u +%FT%TZ)" >"$OUT/meta.json"

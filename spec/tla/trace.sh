#!/usr/bin/env bash
# Records runs of the real CLI on a fake BlueZ, and checks with TLC that each
# one is a run of Link.tla. A damaged copy of each run must be refused.
# TLC names the tla2tools.jar file, OD_SEEDS the count of runs.
set -euo pipefail
cd "$(dirname "$0")"
export TLC=$(realpath "${TLC:-tla2tools.jar}") OD_SEEDS=${OD_SEEDS:-8}
dir=$(mktemp -d)
trap 'find "$dir" -delete' EXIT
(cd ../.. && OD_TRACE=$dir go test ./cmd/opendisplay -run '^TestManyProcessesShareTheDisplay$' -count=1 -timeout 30m)
bad=0
for f in "$dir"/*.tla; do
  n=$(basename "$f" .tla)
  mkdir "$dir/$n"
  cp Link.tla LinkTrace.tla "$dir/$n/"
  cp LinkTrace.cfg.in "$dir/$n/LinkTrace.cfg"
  cp "$f" "$dir/$n/TraceData.tla"
  out=$(cd "$dir/$n" && java -Xmx1500m -XX:+UseParallelGC -cp "$TLC" tlc2.TLC -deadlock -workers auto LinkTrace.tla 2>&1) || true
  case "$n:$out" in
    good*"Invariant NotAtTheEnd is violated"*) echo "ok   $n: the model allows this run" ;;
    bad*"No error has been found"*) echo "ok   $n: refused" ;;
    *) echo "FAIL $n"; tail -20 <<< "$out"; cat "$f"; bad=1 ;;
  esac
done
exit $bad

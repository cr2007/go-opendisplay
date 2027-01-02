#!/usr/bin/env bash
# Runs each TLA+ config with TLC and compares the result with expected.txt:
# the broken rule, or "pass" and the exact count of distinct states.
# TLC names the tla2tools.jar file.
set -euo pipefail
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'find "$tmp" -delete' EXIT
bad=0
[ "$(cut -d' ' -f1 expected.txt)" = "$(ls ./*.cfg | sed 's|./||; s|\.cfg$||' | LC_ALL=C sort)" ] || { echo "expected.txt does not name each .cfg file"; bad=1; }
while read -r cfg want states; do
  model=$(sed -E 's/^(Ahead|Bands|Buzz|Crew|Keys|Link|Parts|Pipe|Session|State).*/\1/' <<< "$cfg")
  java -Xmx1500m -XX:+UseParallelGC -cp "${TLC:-tla2tools.jar}" tlc2.TLC -deadlock \
    -workers auto -metadir "$tmp/$cfg" -config "$cfg.cfg" "$model.tla" > "$tmp/$cfg.out" 2>&1 || true
  got=$(sed -nE 's/^Error: (Invariant|Action property) ([A-Za-z]+).* is violated\.?$/\2/p; s/^Model checking completed\. No error has been found\.$/pass/p' "$tmp/$cfg.out" | head -1)
  if [ "$got" = pass ]; then
    got="pass $(sed -nE 's/^[0-9]+ states generated, ([0-9]+) distinct states found.*/\1/p' "$tmp/$cfg.out" | tail -1)"
    want="$want $states"
  fi
  if [ "$got" = "$want" ]; then
    echo "ok   $cfg: $got"
  else
    echo "FAIL $cfg: got '$got', want '$want'"
    tail -20 "$tmp/$cfg.out"
    bad=1
  fi
done < expected.txt
exit $bad

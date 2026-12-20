#!/usr/bin/env bash
# Checks the proofs in Pipe.lean: no gap, only the standard axioms, and the
# same table as the Go test uses. With -write it writes the table again.
set -euo pipefail
cd "$(dirname "$0")"
table=../../protocol/testdata/lean_acked.txt
out=$(lean --run Pipe.lean)
[ "$(grep -c "depends on axioms: \[propext, Classical.choice, Quot.sound\]" <<< "$out")" = 3 ] || { echo "$out" | grep -v '^[0-9]'; exit 1; }
if [ "${1:-}" = -write ]; then grep '^[0-9]' <<< "$out" > "$table"; fi
diff <(grep '^[0-9]' <<< "$out") "$table"
echo "ok: 3 theorems, $(wc -l < "$table") rows"

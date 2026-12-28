#!/usr/bin/env bash
# Checks each proof in this folder: no gap, only the standard axioms, and the
# same table as its Go test reads. With -write it writes the tables again.
set -euo pipefail
cd "$(dirname "$0")"

check() {
	local file=$1 table=$2 theorems=$3 out axioms
	out=$(lean --run "$file")
	axioms=$(grep -E "depends on axioms|does not depend on any axioms" <<< "$out")
	if [ "$(wc -l <<< "$axioms")" != "$theorems" ] ||
		grep -vqE "depends on axioms: \[propext(, Classical.choice)?(, Quot.sound)?\]$|does not depend on any axioms$" <<< "$axioms"; then
		echo "$file: $axioms"
		exit 1
	fi
	if [ "${WRITE:-}" = 1 ]; then grep '^[0-9]' <<< "$out" > "$table"; fi
	diff <(grep '^[0-9]' <<< "$out") "$table"
	echo "ok: $file, $theorems theorems, $(wc -l < "$table") rows"
}

[ "${1:-}" = -write ] && WRITE=1
check Pipe.lean ../../protocol/testdata/lean_acked.txt 3
check Pitch.lean ../../payload/testdata/lean_pitch.txt 3
check ConfigRead.lean ../../protocol/testdata/lean_config.txt 3
check Nonce.lean ../../testdata/lean_nonce.txt 3

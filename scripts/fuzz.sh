#!/usr/bin/env bash
# Gives each fuzz target of part PART (from 0) of PARTS new random input for TIME, and then for TIME32 as 32-bit code.
# A failure does not stop the other targets. The script prints each input that failed, and fails at the end.
# The checksum of its name gives the part of a target, so the inputs that Go keeps stay with it when a target is added.
# Usage: scripts/fuzz.sh PART PARTS TIME TIME32
set -euo pipefail
list=$(go test -list '^Fuzz' ./... | awk '/^Fuzz/ { names[n++] = $1 } /^ok/ { for (i = 0; i < n; i++) print $2, names[i]; n = 0 }')
count=0
log=$(mktemp)
failed=
while read -r pkg name; do
	if [ -z "$name" ] || [ $(($(cksum <<< "$pkg $name" | cut -d' ' -f1) % $2)) != "$1" ]; then continue; fi
	count=$((count + 1))
	for run in "$(go env GOARCH) $3" "386 $4"; do
		echo "== $pkg $name $run"
		GOARCH=${run% *} go test -run '^$' -fuzz "^$name\$" -fuzztime "${run#* }" -fuzzminimizetime 10x "$pkg" < /dev/null 2>&1 | tee "$log" || failed="$failed $name(${run% *})"
		# A target that skips itself also passes.
		grep -qE 'execs: [1-9]|^(--- )?FAIL' "$log" || failed="$failed $name(${run% *}, no input ran)"
	done
done <<< "$list"
echo "$count targets"
if [ "$count" = 0 ]; then echo "::error::fuzz: part $1 of $2 has no target"; exit 1; fi
if [ -n "$failed" ]; then
	echo "::error::fuzz: these targets failed:$failed"
	git ls-files -o -- '*testdata/fuzz/*' | while read -r f; do echo "::error::$f: $(sed 1d "$f" | tr '\n' ' ' | head -c 2000)"; done
	exit 1
fi

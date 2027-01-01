#!/usr/bin/env bash
# Tests scripts/stable-times.sh in temporary repositories.
# Usage: scripts/stable-times_test.sh
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
fail=0
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

g() { git -C "$tmp/$1" -c user.name=t -c user.email=t@example.com -c commit.gpgsign=false "${@:2}"; }

times() { # repo: the time and name of each file and folder, with .git itself
	(cd "$tmp/$1" && find . -path './.git/*' -prune -o -print0 |
		perl -0ne 'chomp; push @n, $_; END { print((stat)[9], " $_\n") for sort @n }')
}

stable() { (cd "$tmp/$1" && "$root/scripts/stable-times.sh"); }

expect() { # name, want (same or other), two texts
	[ -n "$3" ] && [ "$3" = "$4" ] && got=same || got=other
	if [ "$got" = "$2" ]; then
		echo "ok   $1"
	else
		echo "FAIL $1: got $got, want $2"
		diff <(echo "$3") <(echo "$4") | sed 's/^/     /'
		fail=1
	fi
}

at() { grep " $2\$" <<< "$1"; }

git init -q -b main "$tmp/a"
mkdir -p "$tmp/a/sub/deep" "$tmp/a/other"
echo one > "$tmp/a/sub/deep/a file.txt"
echo two > "$tmp/a/other/two.txt"
echo top > "$tmp/a/top.txt"
g a add . && g a commit -qm first
git clone -q "$tmp/a" "$tmp/b"
find "$tmp/b" -exec touch -t 202001010000 {} +

expect "two clones before the script" other "$(times a)" "$(times b)"
stable a && stable b || { echo "FAIL the script failed"; fail=1; }
first=$(times a)
expect "two clones" same "$first" "$(times b)"
expect "each entry has a time in the past" same "8" \
	"$(awk -v now="$(date +%s)" '$1 < now - 2 { n++ } END { print n }' <<< "$first")"
stable a
expect "a second run" same "$first" "$(times a)"

# The same size, one other byte.
echo onf > "$tmp/b/sub/deep/a file.txt"
stable b
changed=$(times b)
expect "a local change keeps its real time" other "$(at "$first" 'a file.txt')" "$(at "$changed" 'a file.txt')"
expect "a local change is new" same yes \
	"$(perl -e 'print time - (stat shift)[9] < 60 ? "yes" : "no"' "$tmp/b/sub/deep/a file.txt")"
g b commit -qam second
stable b
second=$(times b)
expect "a committed change of one byte" other "$(at "$first" 'a file.txt')" "$(at "$second" 'a file.txt')"
expect "its time is a stable one" other "$(at "$changed" 'a file.txt')" "$(at "$second" 'a file.txt')"
for dir in ./sub/deep ./sub .; do
	expect "the folder $dir of the change" other "$(at "$first" "$dir")" "$(at "$second" "$dir")"
done
expect "another folder" same "$(at "$first" ./other)" "$(at "$second" ./other)"
expect "another file" same "$(at "$first" ./other/two.txt)" "$(at "$second" ./other/two.txt)"

rm "$tmp/a/top.txt"
stable a || { echo "FAIL a deleted file stops the script"; fail=1; }

exit $fail

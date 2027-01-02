#!/usr/bin/env bash
# Starts the program of one release archive on its own system, before the release becomes public.
# scan starts the Bluetooth code. With no adapter it ends with an error (exit code 1), and a crash gives another code.
# Usage: scripts/try-program.sh ARCHIVE vX.Y.Z
set -euo pipefail
dir=$(mktemp -d)
case $1 in
*.zip) unzip -q "$1" -d "$dir" ;;
*) tar -xzf "$1" -C "$dir" ;;
esac
program=$(ls "$dir"/opendisplay*)
fault() { echo "::error::try-program: $(basename "$1"): $2"; exit 1; }

version=$("$program" version -short | tr -d '\r') || fault "$1" "the program does not start"
[ "$version" = "$2" ] || fault "$1" "the program prints \"$version\", not \"$2\""
"$program" help > /dev/null || fault "$1" "help fails"
"$program" render-demo "$dir/board.png" > /dev/null || fault "$1" "render-demo fails"
cmp "$dir/board.png" "$(dirname "$0")/../cmd/opendisplay/demo/light.png" || fault "$1" "render-demo writes a wrong picture"
code=0
said=$("$program" scan 2>&1) || code=$?
echo "scan: exit code $code: $said"
[ $code -le 1 ] || fault "$1" "scan ends with exit code $code"

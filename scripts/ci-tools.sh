#!/usr/bin/env bash
# Installs the tools that some tests need on a CI runner, so that no test skips.
# Usage: scripts/ci-tools.sh [short]. A job with -short gets no zsh and no fish (test-skips.txt).
set -euo pipefail
if [ "$(uname)" = Darwin ]; then
	HOMEBREW_NO_AUTO_UPDATE=1 brew install fish
	exit
fi
packages="bubblewrap dbus"
if [ "${1:-}" != short ]; then packages="$packages zsh fish"; fi
# The image has some of them. With nothing to install, a slow mirror cannot hold the job.
missing=$(for p in $packages; do dpkg -s "$p" > /dev/null 2>&1 || echo "$p"; done)
if [ -n "$missing" ]; then
	sudo apt-get update
	# shellcheck disable=SC2086 # one word for each package
	sudo apt-get install -y $missing
fi
# TestPictureThatIsAMount makes a mount with bwrap, which Ubuntu refuses by default.
sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0

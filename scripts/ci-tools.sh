#!/usr/bin/env bash
# Installs the tools that some tests need on a CI runner, so that no test skips.
set -euo pipefail
if [ "$(uname)" = Darwin ]; then
	HOMEBREW_NO_AUTO_UPDATE=1 brew install fish
	exit
fi
sudo apt-get update
sudo apt-get install -y zsh fish bubblewrap dbus
# TestPictureThatIsAMount makes a mount with bwrap, which Ubuntu refuses by default.
sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0

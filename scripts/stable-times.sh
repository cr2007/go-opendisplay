#!/usr/bin/env bash
# Gives each tracked file and folder a time that comes from its git hash, so that the
# Go test cache sees a new checkout of the same content as the same files (ADR 15).
# A file with a local change keeps its real time. .git gets the time of the root folder,
# because a test that lists the root folder reads it. Run it as the last step before go test.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
root=$(git rev-parse 'HEAD^{tree}')
{
	git --no-optional-locks -c diff.autoRefreshIndex=true diff --no-ext-diff --no-renames --name-only -z HEAD &&
		printf '%s\0' "" "040000 tree $root	." "040000 tree $root	.git" &&
		git ls-tree -r -t -z HEAD
} | perl -0ne '
	chomp;
	if (!$tree) { $_ eq "" ? $tree = 1 : $changed{$_}++; next }
	my ($mode, $hash, $path) = /^(\d+) (?:blob|tree) (\w+)\t(.*)/s or next;
	next if $mode eq "120000" || $changed{$path} || !-e $path;
	my $time = hex substr $hash, 0, 7;
	utime $time, $time, $path or die "stable-times: $path: $!\n";
	$set++;
	END { $? ||= !$set }
'

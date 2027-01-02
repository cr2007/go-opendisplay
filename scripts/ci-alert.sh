#!/usr/bin/env bash
# Opens an issue when a run of the workflow NAME on main fails, or adds a comment to the open one.
# Closes it when a push passes. Needs gh, and REPO, RUN, ATTEMPT, SHA, NAME, EVENT, URL and
# CONCLUSION of the run.
set -euo pipefail
label=ci-failure
title="ci: $NAME failed on main"
open=$(gh issue list -R "$REPO" --label "$label" --state open --json number,title --jq "map(select(.title == \"$title\"))[0].number // empty")
if [ "$CONCLUSION" = success ]; then
	# Only a push makes a release, so a weekly run that passes does not end the problem.
	if [ -n "$open" ] && { [ "$EVENT" = push ] || [ "$NAME" = release ]; }; then
		gh issue close "$open" -R "$REPO" --comment "$NAME passes on $SHA: $URL" < /dev/null
	fi
	exit
fi
# A cancelled job with no steps got no runner: rerun.yml runs it again, but not after attempt 3.
# The gate only repeats the others.
lost=false
if [ "$ATTEMPT" -ge 3 ]; then lost=true; fi
jobs=$(gh api "repos/$REPO/actions/runs/$RUN/attempts/$ATTEMPT/jobs?per_page=100" --jq '.jobs[] |
	select(.name != "gate" and (.conclusion == "failure" or .conclusion == "timed_out" or
		(.conclusion == "cancelled" and ('"$lost"' or (.steps | length) > 0)))) | [.id, (.steps | length), .name] | @tsv')
if [ -z "$jobs" ]; then
	echo "No job failed."
	exit
fi
# The list also holds pull requests of a fork whose branch has the name main.
good=$(gh api "repos/$REPO/actions/workflows/$NAME.yml/runs?branch=main&status=success&per_page=50" --jq '[.workflow_runs[] | select(.event != "pull_request")][0].head_sha // empty')
first=
if [ -n "$good" ]; then first=$(gh api "repos/$REPO/compare/$good...$SHA" --jq '.commits[0].sha // empty'); fi
body=$(mktemp)
{
	echo "$NAME ($EVENT) failed on main at $SHA: $URL"
	echo
	if [ "$NAME" = fuzz ]; then
		echo "Random input found this. The fault can be older than the last night that passed."
	else
		echo "Last commit that passed: ${good:-not known}.${first:+ First commit after it: $first.}"
	fi
	while IFS=$'\t' read -r id steps job; do
		if [ "$steps" = 0 ]; then
			printf '\n### %s\n\nGitHub gave this job no runner in %s attempts. Run it again by hand (AGENTS.md).\n' "$job" "$ATTEMPT"
			continue
		fi
		printf '\n### %s\n\n```text\n' "$job"
		gh api --allow-escape-sequences "repos/$REPO/actions/jobs/$id/logs" | sed -E $'s/^[^ ]+Z //; s/\x1b\\[[0-9;]*m//g; s/```/~~~/g; /^Post job cleanup/,$d' |
			grep -E -A 6 '^ *--- FAIL|^FAIL|^panic:|DATA RACE|^FAIL |^Skipped, and|^go test says ok|##\[error\]' | cut -c1-300 | sed 60q || true
		echo '```'
	done <<< "$jobs"
	if [ "$NAME" = fuzz ]; then
		printf '\nThe artifact of the run holds each input as a file: put it back in its testdata folder, and go test fails again. A later night that passes proves nothing, so close this issue by hand.\n'
	else
		printf '\nA push that fails makes no release.\n'
	fi
	printf '\nFind the cause first. Do not delete, skip or repeat a test to get a pass (AGENTS.md).\n'
} > "$body"
gh label create "$label" -R "$REPO" --force --description "A run on main failed" > /dev/null
if [ -n "$open" ]; then
	gh issue comment "$open" -R "$REPO" --body-file - < "$body"
else
	gh issue create -R "$REPO" --label "$label" --title "$title" --body-file - < "$body"
fi

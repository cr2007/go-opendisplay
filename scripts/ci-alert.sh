#!/usr/bin/env bash
# Opens an issue when a run of the workflow NAME on main fails, or adds a comment to the open one.
# Closes it when a run passes.
# Needs gh, and REPO, RUN, ATTEMPT, SHA, NAME, URL and CONCLUSION of the run.
set -euo pipefail
label=ci-failure
title="ci: $NAME failed on main"
open=$(gh issue list -R "$REPO" --label "$label" --state open --json number,title --jq "map(select(.title == \"$title\"))[0].number // empty")
if [ "$CONCLUSION" = success ]; then
	[ -z "$open" ] || gh issue close "$open" -R "$REPO" --comment "$NAME passes on $SHA: $URL" < /dev/null
	exit
fi
jobs=$(gh api "repos/$REPO/actions/runs/$RUN/attempts/$ATTEMPT/jobs?per_page=100" --jq '.jobs[] | select(.conclusion == "failure") | [.id, .name] | @tsv')
if [ -z "$jobs" ]; then
	echo "No job failed."
	exit
fi
good=$(gh api "repos/$REPO/actions/workflows/$NAME.yml/runs?branch=main&status=success&per_page=1" --jq '.workflow_runs[0].head_sha')
first=$(gh api "repos/$REPO/compare/$good...$SHA" --jq '.commits[0].sha')
body=$(mktemp)
{
	echo "$NAME failed on main at $SHA, so there is no release: $URL"
	echo
	echo "Last commit that passed: $good. First commit after it: $first."
	while IFS=$'\t' read -r id job; do
		printf '\n### %s\n\n```text\n' "$job"
		gh api --allow-escape-sequences "repos/$REPO/actions/jobs/$id/logs" | sed -E $'s/^[^ ]+Z //; s/\x1b\\[[0-9;]*m//g; s/```/~~~/g; /^Post job cleanup/,$d' |
			grep -E -A 6 '^ *--- FAIL|^FAIL|^panic:|DATA RACE|^FAIL |^Skipped, and|##\[error\]' | cut -c1-300 | sed 60q || true
		echo '```'
	done <<< "$jobs"
	printf '\nFind the cause first. Do not delete, skip or repeat a test to get a pass (AGENTS.md).\n'
} > "$body"
gh label create "$label" -R "$REPO" --force --description "A run on main failed" > /dev/null
if [ -n "$open" ]; then
	gh issue comment "$open" -R "$REPO" --body-file - < "$body"
else
	gh issue create -R "$REPO" --label "$label" --title "$title" --body-file - < "$body"
fi

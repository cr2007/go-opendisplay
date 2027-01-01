#!/usr/bin/env bash
# Runs the failed jobs of RUN again when some got no runner, and no job failed by itself. A repeat
# of a failed test could turn a flaky pass into a release. Needs gh, and REPO, RUN, SHA and BRANCH.
set -euo pipefail
# The gate only repeats the others. A cancelled job with steps reached its time limit.
queued=$(gh api "repos/$REPO/actions/runs/$RUN/jobs?per_page=100" --jq '[.jobs[] | select(.name != "gate")] |
	if any(.[]; .conclusion == "failure" or .conclusion == "timed_out" or (.conclusion == "cancelled" and (.steps | length) > 0))
	then 0 else map(select(.conclusion == "cancelled")) | length end')
tip=$(gh api "repos/$REPO/branches/$BRANCH" --jq .commit.sha 2> /dev/null || true)
if [ "$queued" -gt 0 ] && [ "$tip" = "$SHA" ]; then
	echo "$queued job(s) got no runner, and no job failed: run $RUN again"
	gh run rerun "$RUN" --failed -R "$REPO"
else
	echo "$queued job(s) to run again, tip ${tip:-none}: nothing to do"
fi

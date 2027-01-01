#!/usr/bin/env bash
# Finds out whether a job passed before with the same files. Usage:
#   .github/green.sh JOB HASH_OF_THE_FILES
# The marker of a pass is an artifact, because each branch can read it. That
# is not so for a cache. It writes marker=NAME, and green=RUN when a run of
# this repository with the same .github has the marker: a changed workflow
# could upload any name. With no answer from GitHub, the job tests.
set -euo pipefail
[[ $2 =~ ^[0-9a-f]{64}$ ]] || { echo "not a hash: $2"; exit 1; }
marker=green-$1-$2
found=$(gh api "repos/$GITHUB_REPOSITORY/actions/artifacts?name=$marker" --jq '
  [.artifacts[] | select(.expired | not) | .workflow_run
    | select(.head_repository_id == .repository_id)][0] // empty | "\(.id) \(.head_sha)"') || found=
echo "marker=$marker" >> "$GITHUB_OUTPUT"
if [ -n "$found" ] && [ "$(gh api "repos/$GITHUB_REPOSITORY/git/trees/${found#* }:.github" --jq .sha)" = "$(git rev-parse HEAD:.github)" ]; then
  echo "green=${found% *}" >> "$GITHUB_OUTPUT"
  echo "$1: the same files passed in run ${found% *}." | tee -a "$GITHUB_STEP_SUMMARY"
fi

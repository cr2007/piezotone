#!/usr/bin/env bash
# Opens one issue for each failed job of this run, with the command and the
# end of the log. A job that got no computer was not tested: it is no
# failure and no pass, and rerun.yml starts it again. When all jobs pass,
# it closes the issues. Needs GH_TOKEN with issues: write.
set -euo pipefail
export GH_REPO=$GITHUB_REPOSITORY
url=$GITHUB_SERVER_URL/$GH_REPO/actions/runs/$GITHUB_RUN_ID
issues=$(gh issue list --label night --state open --json number,title --jq '.[] | "\(.number)\t\(.title)"')
body=$(mktemp) log=$(mktemp)
bad=0 missed=0
while IFS=$'\t' read -r id result steps name; do
  if [ "$result" = cancelled ] && [ "$steps" = 0 ]; then
    echo "$name: not tested. GitHub gave it no computer." | tee -a "$GITHUB_STEP_SUMMARY"
    missed=1
    continue
  fi
  case $result in success | skipped | running) continue ;; esac
  bad=1
  gh api --allow-escape-sequences "repos/$GH_REPO/actions/jobs/$id/logs" | tr -d '\r' | sed -E 's/^[^ ]+Z //; s/```/~~~/g' |
    awk '/^##\[group\]Run /{step=""} /^##\[error\]/{exit} {step=step $0 "\n"} END{printf "%s", step}' > "$log"
  {
    printf 'The job %s failed on main at %s: %s\n\n## The command\n\n```sh\n' "$name" "$GITHUB_SHA" "$url"
    sed -nE $'s/^\x1b\\[36;1m(.*)\x1b\\[0m$/\\1/p' "$log"
    printf '```\n\n## The end of the log\n\n```text\n'
    sed -E $'1,/^##\\[endgroup\\]/d; s/\x1b\\[[0-9;]*m//g' "$log" | tail -n 60 | cut -c1-300
    printf '```\n\n## Rules for the repair\n\nAGENTS.md, section CI.\n'
  } > "$body"
  title="night: $name fails"
  open=$(awk -F '\t' -v title="$title" '$2 == title { print $1; exit }' <<< "$issues")
  if [ -n "$open" ]; then
    gh issue comment "$open" --body-file "$body"
  else
    gh label create night --force --description "The night run failed on main" > /dev/null
    gh issue create --label night --title "$title" --body-file "$body"
  fi
done < <(gh api "repos/$GH_REPO/actions/runs/$GITHUB_RUN_ID/attempts/$GITHUB_RUN_ATTEMPT/jobs?per_page=100" \
  --jq '.jobs[] | [.id, .conclusion // "running", (.steps | length), .name] | @tsv')
if [ $((bad + missed)) = 0 ]; then
  while IFS=$'\t' read -r number _; do
    [ -z "$number" ] || gh issue close "$number" --comment "The night run passes at $GITHUB_SHA: $url" < /dev/null
  done <<< "$issues"
fi
exit $bad

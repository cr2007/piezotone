#!/usr/bin/env bash
# Runs one group of tests. Each test of the group must pass: "go test" also
# ends with 0 when a test skips, or when it does not run.
# Usage: .github/test.sh rules|slow|code|all [GO_TEST_FLAG...]
set -u
rules='Test(WritingRules|CommentForm|AgentsRulesAppearOnce)' # they read comments and documents
slow=TestExpm1IsMonotoneOnEveryShortLogValue                 # 1.1e9 values
only=. but='^$' packages=./...
case $1 in
  rules) only="^$rules\$" packages=. ;;
  slow) only="^$slow\$" packages=. ;;
  code) but="^($rules|$slow)\$" ;;
  all) ;;
  *) exit 2 ;;
esac
shift
log=$(mktemp)
trap 'rm "$log"' EXIT
SLOW_TESTS=1 go test -v -count=1 -timeout 60s -run "$only" -skip "$but" "$@" "$packages" > "$log" 2>&1
result=$?
echo "== $(go env GOOS GOARCH | xargs)"
grep -vE '^ *(=== |--- PASS)' "$log"
if grep -E -- '--- SKIP' "$log"; then
  echo "FAIL: a test skips. Give it what it needs."
  result=1
fi
if ! diff <(git grep -ahoE '^func (Test|Fuzz|Example)[A-Za-z0-9_]*' -- '*_test.go' ':!.github' | cut -d' ' -f2 | grep -E "$only" | grep -vE "$but" | sort) \
  <(grep -oE '^--- PASS: [A-Za-z0-9_]+' "$log" | cut -d' ' -f3 | sort); then
  echo "FAIL: '<' names a test in the files with no pass."
  result=1
fi
exit "$result"

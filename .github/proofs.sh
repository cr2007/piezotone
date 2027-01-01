#!/usr/bin/env bash
# Checks the reasons that the commits since BASE give for their tests.
#   Test-Proof: TEST FILE SED_SCRIPT  a new test passes on the old code. The
#       script plants a fault in FILE. TEST must fail, and each other test
#       must pass: if another test catches the fault too, TEST is not needed.
#   Test-Changed: TEST: REASON        the old version of TEST fails on the new
#       code. TEST is "build" when the old tests do not build.
#   Test-Removed: FILE: REASON        a test input is gone.
# Usage: .github/proofs.sh BASE
set -euo pipefail
base=$(git rev-parse "$1") dir=$(mktemp -d) bad=0
git worktree add -q --detach "$dir/tree" HEAD
trap 'git worktree remove --force "$dir/tree"' EXIT
fail() { echo "FAIL $*"; bad=1; }
tests() { (cd "$dir/tree" && go test -count=1 -timeout 60s "$@" ./...) > "$dir/out" 2>&1; }
trailers() { git log --format="%(trailers:key=$1,valueonly,unfold)" "$base..HEAD"; }
need() { trailers "$1" | grep -F "$2: " || fail "$3 Add the trailer: $1: $2: REASON"; }

while read -r name file script; do
  [ -n "$name" ] || continue
  sed -i -e "$script" "$dir/tree/$file" || true
  if [[ $file == *_test.go ]]; then
    fail "$name: plant the fault in the program, not in a test"
  elif git -C "$dir/tree" diff --quiet; then
    fail "$name: the sed script changes nothing in $file"
  elif ! tests -run '^$'; then
    fail "$name: the planted fault does not build"
  elif tests -run "^$name\$"; then
    fail "$name passes with its planted fault"
  elif ! tests -skip "^$name\$|Rules|CommentForm"; then
    fail "$name is not needed: another test catches its planted fault"
    grep -E '^ *--- FAIL' "$dir/out"
  else
    echo "ok   only $name catches: $script"
  fi
  git -C "$dir/tree" checkout -q -- .
done < <(trailers Test-Proof)

while read -r file; do
  need Test-Removed "$file" "$file is gone."
done < <(git diff --name-only --diff-filter=D "$base" HEAD -- '*testdata/*')

tests_of=('*_test.go' '*testdata/*' ':!.github')
git -C "$dir/tree" rm -rq -- "${tests_of[@]}"
git -C "$dir/tree" checkout -q "$base" -- "${tests_of[@]}"
if ! tests -skip 'Rules|CommentForm'; then
  names=$(grep -oE '^--- FAIL: \w+|build failed' "$dir/out" | sed 's/^--- FAIL: //; s/ failed//' | sort -u) || true
  for name in ${names:-build}; do
    need Test-Changed "$name" "The old $name fails on the new code."
  done
fi
exit $bad

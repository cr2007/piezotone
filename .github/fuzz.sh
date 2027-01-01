#!/usr/bin/env bash
# Runs each fuzz target for the given time. Usage: .github/fuzz.sh TIME
set -uo pipefail
result=0
for package in $(go list ./...); do
  for name in $(go test -list '^Fuzz' "$package" | grep '^Fuzz'); do
    go test -run '^$' -fuzz "^$name\$" -fuzztime "$1" -fuzzminimizetime 5s "$package" || result=1
  done
done
git ls-files -o --exclude-standard | xargs -r tail -n +1 # the inputs that failed
exit $result

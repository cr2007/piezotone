#!/bin/sh
# Puts each past bug back into a copy of its spec and checks that TLC
# rejects the copy (docs/adr/0007). A witness checks that the spec can reach
# an edge case that no invariant covers.
# Usage: docs/tla/mutants.sh TLA2TOOLS_JAR SCRATCH_DIR, from the repository root.
set -eu
jar=$1
mkdir -p "$2"
dir=$(cd "$2" && pwd)
failed=0

# tlc SPEC CFG WANT: runs TLC and fails unless its output contains WANT.
tlc() {
  out=$(java -Xmx1g -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers 1 \
    -metadir "$dir/states" -config "$2" "$1" 2>&1) || true
  rm -rf "$dir/states"
  case $out in
  *"$3"*) echo "ok: $1 with $2: $3" ;;
  *)
    echo "FAIL: $1 with $2: want \"$3\""
    echo "$out" | tail -n 20
    failed=1
    ;;
  esac
}

# mutant NAME SPEC CFG SED WANT: checks the spec with the past bug NAME put
# back by the sed script SED.
mutant() {
  mkdir -p "$dir/$1"
  cp "$3" "$dir/$1/"
  sed -e "$4" "docs/tla/$2.tla" >"$dir/$1/$2.tla"
  if cmp -s "docs/tla/$2.tla" "$dir/$1/$2.tla"; then
    echo "FAIL: mutant $1 does not change $2.tla: update its sed script"
    failed=1
    return
  fi
  tlc "$dir/$1/$2.tla" "$dir/$1/$(basename "$3")" "$5"
}

printf 'SPECIFICATION Spec\nCONSTANT PartialWrites = TRUE\nINVARIANT NoWarningWithNoSteps\n' >"$dir/CLIWitness.cfg"

tlc docs/tla/CLI.tla "$dir/CLIWitness.cfg" "Invariant NoWarningWithNoSteps is violated"

mutant oggRateZero DecodeOgg docs/tla/DecodeOgg.cfg \
  's|IF r <= 0 THEN Stop("rateError")|IF FALSE THEN Stop("rateError")|' \
  "Invariant RateKnown is violated"
mutant oggEOFBeforeLimit DecodeOgg docs/tla/DecodeOgg.cfg \
  's|/\\ IF Len(s2) > Cap(rate) THEN Stop("tooLong")|/\\ IF err = "eof" THEN Stop("ok")|
   s|ELSE IF err = "eof" THEN Stop("ok")|ELSE IF Len(s2) > Cap(rate) THEN Stop("tooLong")|' \
  "Invariant CapHolds is violated"
mutant oggChannelsNotCounted DecodeOgg docs/tla/DecodeOgg.cfg \
  's|ELSE IF Len(s2) > ChCap(rate, ch) THEN|ELSE IF FALSE THEN|' \
  "Invariant WorkBounded is violated"
mutant mp3RateChange DecodeMP3 docs/tla/DecodeMP3.cfg \
  's|ELSE IF rate # 0 /\\ f.rate # rate THEN|ELSE IF FALSE THEN|' \
  "Invariant OneRate is violated"
mutant flacLimitByTime DecodeFLAC docs/tla/DecodeFLAC.cfg \
  's|^Cap(r) == CapPerHz \* Min(r, LimitRate)$|Cap(r) == CapPerHz * r|' \
  "Invariant SamplesBounded is violated"
mutant flacRateChange DecodeFLAC docs/tla/DecodeFLAC.cfg \
  's|IF r # 0 /\\ r # rate THEN|IF FALSE THEN|' \
  "Invariant OneRate is violated"
mutant cliHelpExit2 CLI docs/tla/CLI.cfg \
  "s|exit' = IF err = \"help\" THEN 0 ELSE 2|exit' = 2|" \
  "Invariant ExitCode is violated"
mutant cliFlagErrorTwice CLI docs/tla/CLI.cfg \
  's|IF err \\in {"help", "flag"} THEN|IF err = "help" THEN|' \
  "Invariant ExactlyOne is violated"
mutant cliNoStepsDropsWarnings CLI "$dir/CLIWitness.cfg" \
  's|(Go("write") \\/ Fail("noSteps")) /\\ Warnings|((Go("write") /\\ Warnings) \\/ (Fail("noSteps") /\\ Print(<<>>)))|' \
  "No error has been found"

# No past bug is in these two specs, so the faults are invented.
mutant workersTakeTheSameFrame Workers docs/tla/Workers.cfg \
  "s|next' = next + b|next' = next + 1|" \
  "Invariant NoFrameTwice is violated"
mutant streamHoldsOneFrameLess Stream docs/tla/Stream.cfg \
  's|^K(s) == Window\[s\]\[1\] + Window\[s\]\[2\] + 1$|K(s) == Window[s][1] + Window[s][2]|' \
  "Invariant WindowStagesWithinK is violated"

exit $failed

# piezotone

Rules for coding agents and people who change this repository.

## Writing

- Write docs, comments and commit messages in ASD-STE100 Simplified Technical English. No em dashes, no emoji. `TestWritingRules` in `agents_test.go` checks the dashes, the emoji and a list of filler words in every `.go`, `.md`, `.tla`, `.cfg`, `.lean` and `.yml` file.
- Cite a primary source for each algorithm or format in its ADR (`docs/adr`) or in the doc comment of an exported name.

## Comments

`TestCommentForm` in `comments_test.go` checks these rules.

- Every function and method has a Go doc comment (https://go.dev/doc/comment): a full sentence that starts with its name and says what it returns or does. Use "reports whether" for a boolean. Link exported names as `[Name]` or `[pkg.Name]`. Go doc has no `@param` tags: name the parameters and the units in the sentence. Keep it brief: enough for an IDE hover, not a manual.
- Inside a function, write only step lines: `// Step N: <what this part does>`, or `// Step N.M: ...` inside a long step. At most 12 words. Numbers go up by one. Mark the major parts of a long function; a short function needs none.
- Write no other implementation comments. Comments go stale, no check enforces them, and they hold excuses for a workaround. Put the reason somewhere else:
  - the what: a name (a function, a variable, a named constant or condition);
  - the why of a check: the test name, the subtest name or the failure message;
  - the why of a design decision: an ADR in `docs/adr` (Nygard format: context, decision, evidence, consequences);
  - a known hack: a GitHub issue.
- Doc comments of types, fields, constants and variables, the package doc and `//go:` directives are allowed.
- When a review corrects the same thing twice, turn it into a test or a check, not into a new line in this file.

## Git

- Conventional Commits, signed (SSH). Stage by exact path. No attribution or co-author lines.

## Code

- TDD: a failing test first, also for each bug report. If a test fails, find the cause. Do not change the test to make it pass.
- Keep the module cgo-free: `CGO_ENABLED=0 go build ./...` must pass.
- Keep `_test.go` files next to their code (Go convention). Shared inputs go in `testdata/`.
- Name a test file after the code it tests (`pitch_test.go` for `pitch.go`), not after how the tests came about.
- Do not add caches to the program. Make the slow part faster.
- Output semitones only. Quarter tones lower the error in cents but sound wrong.
- Never commit audio files from users (ringtones, songs, recordings). Tests use synthetic signals only.

## Checks

- `gofmt -l .` and `go test ./...` must pass. `go test` runs the main checks of `go vet`.
- `TestExpm1IsMonotoneOnEveryShortLogValue` checks the Go standard library on 1.1e9 values, so it runs only with `SLOW_TESTS=1`. CI runs it in the job `formal`, and each night on arm64, Windows and macOS. After a change of the Go version, run `SLOW_TESTS=1 go test -run Expm1IsMonotone .`.
- `TestGolden` compares the CLI output byte for byte. When a change should change the output, check the change, run
  `go test ./cmd/piezotone -run Golden -update` and review the diff. Never update the files to hide a failure.
- After a change to a parser, run its fuzz test for 60 s with a memory limit and `-fuzzminimizetime 5s`: `capped -m 4G go test -run '^$' -fuzz <Name> -fuzztime 60s -fuzzminimizetime 5s .`. A fuzz input can make a parser allocate gigabytes. With the default minimize time, one worker can spend the whole 60 s on one input, and the run passes after a few hundred inputs. A fuzz target maps its inputs only into the range where its checks hold.
- After a change to `pitch.go`, `spectrum.go`, `salience.go`, `notes.go` or `drums.go`, `go test -run '^$' -bench FromPCM .` must not get slower.
- After a change to speed or memory, measure the times and the memory in `README.md` again and correct them in the same PR.
- After a change to a decoder loop or the CLI exit path, run its TLA+ spec in `docs/tla`. After a change to `Fit`, `Encode` or `viterbi`, run `lean docs/lean/Piezotone.lean`. ADR 0007 gives the commands. CI runs every spec and the Lean file on Linux (job `formal`).
- The Lean vectors (`lean-*.jsonl` in `testdata`, `opendisplay/testdata` and `rtttl/testdata`) and `cmd/piezotone/testdata/CLI.dot` are generated: after a change to the model, write them again with the commands in ADR 0007 and review the diff. Never edit them, or a replay test, to hide a difference. When a fix closes a bug that a spec covers, add its mutant to `docs/tla/mutants.sh`.
- Remove a test only when it kills no mutant that no other test kills, and no spec or past bug needs it. Keep error-path tests: gremlins has no mutant that deletes a statement, so they kill no mutant. An error-path test can go only when a kept test reaches the same error return. A merge into a table test that keeps every input and every check of the old tests needs no mutation run.

## CI

- docs/adr/0008 gives the reason for each check. `test.yml` runs on each push what the change can break. `night.yml` runs the slow checks and the other systems when `main` changed.
- A new test must fail on the old code. If it passes there, plant a fault that no other test catches, and name it in the commit: `Test-Proof: TEST FILE SED_SCRIPT`. A removed test or test input needs `Test-Removed: NAME: reason`. An old test that fails on the new code needs `Test-Changed: TEST: reason`. The job `new-tests` checks all three. Before you write a test, look for an old test that can take the new case.
- Do not check a time in a test: on a fast computer the fault passes. Make the extra work fail, as `TestHeldKeysTopReadsNoNoteUnderTheTop` does, or make the slow loop endless, so that the time limit of `go test` ends it.
- No test skips in CI. A test that needs a tool or a file makes it itself.
- Never repeat a failed test to make it pass. Find the cause.
- For an issue of the night run: open a pull request with a test that fails, and then the fix. Do not merge it. Do not skip or delete a test, and do not change `.github`. After 2 tries that fail, stop and write in the issue what you know.

## MIDI

- docs/adr/0001 and 0002 give the melody pick and the MIDI reader.

- `readSMF` in `smf.go` reads MIDI files by the rules of gomidi v2.3.24 `smf.ReadFrom`, plus the repairs of `checkTracks`
  in `smf_test.go`. After a change to the MIDI reader, run `FuzzReadSMF` for 60 s: it compares the two readers.
- MIDI references have faults: mido drops the ticks after an unknown meta event (type 0x79); pretty_midi reads tempo
  from track 0 only. At equal ticks, the later tempo event wins. Check the bytes before you call a difference a piezotone bug.
- FromMIDI starts a melody at its first note.

# piezotone

Rules for coding agents and people who change this repository.

## Writing

- Write docs, comments and commit messages in ASD-STE100 Simplified Technical English. No em dashes, no emoji.
- Cite a primary source for each algorithm or format in a code comment.

## Git

- Conventional Commits, signed (SSH). Stage by exact path. No attribution or co-author lines.

## Code

- TDD: a failing test first, also for each bug report. If a test fails, find the cause. Do not change the test to make it pass.
- Keep the module cgo-free: `CGO_ENABLED=0 go build ./...` must pass.
- Keep `_test.go` files next to their code (Go convention). Shared inputs go in `testdata/`.
- Do not add caches. Make the slow part faster.
- Output semitones only. Quarter tones lower the error in cents but sound wrong.
- Never commit audio files from users (ringtones, songs, recordings). Tests use synthetic signals only.

## Checks

- `gofmt -l .`, `go vet ./...` and `go test ./...` must pass. CI runs them on Linux, macOS and Windows.
- `TestGolden` compares the CLI output byte for byte. When a change should change the output, check the change, run
  `go test ./cmd/piezotone -run Golden -update` and review the diff. Never update the files to hide a failure.
- After a change to a parser, run its fuzz test for 60 s with a memory limit. A fuzz input can make a parser allocate gigabytes.
- After a change to `pitch.go`, `go test -run '^$' -bench FromPCM .` must not get slower.

## MIDI

- gomidi allocates the length that a meta or sysex event claims before it reads the data. `checkTracks` in `midi.go`
  cuts the file before such an event. Keep this when you change the MIDI reader.
- MIDI references have faults: mido drops the ticks after an unknown meta event (type 0x79); pretty_midi reads tempo
  from track 0 only. At equal ticks, the later tempo event wins. Check the bytes before you call a difference a piezotone bug.
- FromMIDI starts a melody at its first note.

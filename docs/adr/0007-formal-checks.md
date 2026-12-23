# 7. Check loop logic with TLA+ and integer claims with Lean

Status: accepted, 2026-12

## Context

The tests run the Go code on inputs that we can make. Two kinds of fault stay out of their reach:

- A decoder loop does what a library call returns. A test cannot make go-mp3, mewkiz/flac or oggvorbis return a bad value, so the loop logic for those values was never run.
- The README and the ADRs claim integer facts about every output: 400 to 12000 Hz, 5 ms steps with no drift, at most 1275 ms per step, a melody that is mostly in range does not move. A test checks some inputs, not all.

Past bugs were of these kinds: 20 fixes fall into 6 root-cause classes, and 5 of the 6 are input domains that no test covered (`*_test.go` property tests now cover each class; each fails on the commit before its fix).

## Decision

- **TLA+** (`docs/tla`): one spec for each decoder loop (`DecodeMP3`, `DecodeFLAC`, `DecodeOgg`) and one for the CLI end states (`CLI`). One TLA+ step is one turn of the Go loop, with the checks in the order of the Go code. The library call is nondeterministic: any value in a small domain. The constant `Promises` limits the values to what the library source promises, and each `.cfg` lists only the promises that the library keeps (file and line in the spec). TLC checks termination, slice bounds, divisions, that no sample is lost, the length limit and the error of each end state.
- **Lean 4** (`docs/lean/Piezotone.lean`, core Lean, no Mathlib): a model of the integer parts of `opendisplay.Fit`, `rtttl.Encode` and the Viterbi search, with proofs. Each Lean definition has the name of its Go function. The loops are total functions, so Lean also proves that each loop ends.
- A model is not the code. Each model has a Go test that ties it to the code: the property tests, the constants (`MaxIndex - MinIndex = 117 >= 23`) and a differential run of the Lean model against `Fit` and `Encode` (0 differences on 1,100 random cases).

Run them after a change to a decoder loop, the CLI exit path, `Fit`, `Encode` or `viterbi`:

```sh
java -cp tla2tools.jar tlc2.TLC -noGenerateSpecTE -config docs/tla/DecodeOgg.cfg docs/tla/DecodeOgg.tla
lean docs/lean/Piezotone.lean
```

## Evidence

TLA+ found, by removing one library promise at a time and by reading the library code that each promise needs:

- oggvorbis v1.0.6 does not check its header: a channel count of 0 and a bad end granule crashed the CLI with a stack trace, and a sample rate of 0 gave "longer than 30 min" for a 1 s file.
- go-mp3 reads any valid frame header: two joined files of different rates gave the wrong length.
- The 30 min limit counted time, not samples: 28 min of 192 kHz silence in a 4.4 MB FLAC used 7.3 to 8.1 GB in three runs.
- The CLI printed a flag error twice, exited 2 for `-h` and dropped the Fit warnings when no step was left.
- The order of the Ogg checks matters: with the EOF check before the length check, a read that gives data and EOF together passes the limit.
- The FLAC loop has no progress check; it ends only because mewkiz/flac reads the frame sync code first (frame/frame.go:230).

Lean proves 75 theorems with no `sorry` (62 in the first model; 13 more for the linear-time Viterbi pass): the weighted median is in any interval that holds more than half of the time (so a few short notes cannot move a melody, issue #3); the octave fold ends in range for every integer when the range is 24 indexes wide or more; the 5 ms grid never drifts more than 2 ms from the true time; a long note splits into pieces of 1 to 1275 ms that add up; the Viterbi search finds the best path. The proof that the octave loops end also showed how long they run: one step per octave, so MIDI 2^38 took about 90 s in `Encode` (now one division, `octavesIntoRange`; Lean proves that it gives the result of the loop for every integer).

Two more specs check the speed and memory work. `Workers` models `inBlocks`: each frame is processed exactly once, every run ends, no two workers share a buffer, and the voiced count and the best contrast do not depend on the order of the workers (with the mutex removed, TLC finds a lost update). `Stream` models the FromPCM stages over a stream of frames: the spectra can stream, but the silence floor, the onset peaks and the drum peaks use the largest value of the whole input, and the Viterbi search, the repeat split and fixSpikes need a whole voiced run, note or rest. So FromPCM keeps its frame grids; see ADR 0003.

## Consequences

- The specs use small domains: they show that the loop logic is right for those sizes. The Lean model uses unbounded integers and does not model Go integer overflow. Because of this, `octavesIntoRange` is exact for every int except the lowest 141 values in opendisplay and the lowest 72 in rtttl, where the subtraction wraps: there the pitch class is wrong but the note stays in range. FromMIDI and FromPCM give 0 to 127.
- When a decoder loop or the CLI exit path changes, change its spec in the same commit. When `Fit`, `Encode` or `viterbi` changes, change the model or say in the commit why the proofs still hold.
- CI runs TLC (tla2tools 1.8.0, build cc8aa01 of 2026-12-24) on every spec in `docs/tla` and Lean on `Piezotone.lean` (the version in `docs/lean/lean-toolchain`), in the job `formal` on Linux. The job checks the SHA-256 of tla2tools and of the elan v4.5.0 release archive. Upstream replaces the v1.8.0 jar after each push to its master branch, so a failed TLC checksum means a new build: run the specs on it, then update the hash. The Lean toolchain archive that elan downloads has no published checksum, so the job cannot check it. Before 2026-12-23, CI did not run them.
- Found and left open: a FLAC frame header can declare other bits per sample than STREAMINFO, and Decode scales by STREAMINFO (mewkiz/flac does not check, frame/frame.go:324-363; not reproduced). RFC 9639 section 9 allows the change and says that a decoder "MAY choose to stop decoding on such a change"; stopping with an error is the smallest fix. A closed stdout pipe ends the CLI with SIGPIPE, exit 141 and no message; the CLI model does not include it.

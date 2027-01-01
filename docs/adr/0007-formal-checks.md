# 7. Check loop logic with TLA+ and integer claims with Lean

Status: accepted, 2026-12

## Context

The tests run the Go code on inputs that we can make. Two kinds of fault stay out of their reach:

- A decoder loop does what a library call returns. A test cannot make go-mp3, mewkiz/flac or oggvorbis return a bad value, so the loop logic for those values was never run.
- The README and the ADRs claim integer facts about every output: 403 to 11840 Hz, 5 ms steps with no drift, at most 1275 ms per step, a melody that is mostly in range does not move. A test checks some inputs, not all.

Past bugs were of these kinds: 20 fixes fall into 6 root-cause classes, and 5 of the 6 are input domains that no test covered (`*_test.go` property tests now cover each class; each fails on the commit before its fix).

## Decision

- **TLA+** (`docs/tla`): one spec for each decoder loop (`DecodeMP3`, `DecodeFLAC`, `DecodeOgg`) and one for the CLI end states (`CLI`). One TLA+ step is one turn of the Go loop, with the checks in the order of the Go code. The library call is nondeterministic: any value in a small domain. The constant `Promises` limits the values to what the library source promises, and each `.cfg` lists only the promises that the library keeps (file and line in the spec). TLC checks termination, slice bounds, divisions, that no sample is lost, the length limit and the error of each end state.
- **Lean 4** (`docs/lean/Piezotone.lean`, core Lean, no Mathlib): a model of the integer parts of `opendisplay.Fit`, `rtttl.Encode` and the Viterbi search, with proofs. Each Lean definition has the name of its Go function. The loops are total functions, so Lean also proves that each loop ends.
- A model is not the code. These checks tie each model to the code, so that a change to the code, to the model or to a test that breaks the tie fails in CI:

| Model | What ties it to the code |
|---|---|
| Lean: `Fit`, `Encode`, `viterbi` | `lean --run` writes test vectors (section 7 of the Lean file): exhaustive grids in small ranges around each boundary. `TestFitMatchesTheLeanModel`, `TestEncodeMatchesTheLeanModel` and `TestViterbiMatchesTheLeanModel` replay them on the Go code. CI writes the vectors again and fails on a diff. |
| TLA+: `CLI` | TLC dumps the state graph to `cmd/piezotone/testdata/CLI.dot`. `TestCLIFollowsEveryPathOfTheModel` turns the steps of each path into one CLI call and checks the end state: exit code, output file and stderr lines. CI dumps the graph again and fails on a diff. |
| TLA+: past bugs | `docs/tla/mutants.sh` puts each past bug back into a copy of its spec; TLC must reject the copy. The witness `NoWarningWithNoSteps` covers the one bug that no invariant can catch. |
| TLA+: `DecodeMP3`, `DecodeFLAC`, `DecodeOgg` | No path replay: the environment is the decoder library, and `decode.go` has no seam for a fake library. Tests with crafted files in `decode_test.go` cover the past bugs. |
| TLA+: `Workers`, `Stream` | No path replay: a test cannot choose the order of the goroutines, and `Stream` models a limit of the design (ADR 0003), not one function. |

Run them after a change to a decoder loop, the CLI exit path, `Fit`, `Encode` or `viterbi`. `-fp 0` fixes the fingerprints, so that the dump is the same on each run:

```sh
java -cp tla2tools.jar tlc2.TLC -config docs/tla/DecodeOgg.cfg docs/tla/DecodeOgg.tla
docs/tla/mutants.sh tla2tools.jar "$(mktemp -d)"
java -cp tla2tools.jar tlc2.TLC -workers 1 -fp 0 -dump dot,actionlabels /tmp/CLI.dot -config docs/tla/CLI.cfg docs/tla/CLI.tla && cp /tmp/CLI.dot cmd/piezotone/testdata/
lean docs/lean/Piezotone.lean
lean --run docs/lean/Piezotone.lean
```

## Evidence

TLA+ found, by removing one library promise at a time and by reading the library code that each promise needs:

- oggvorbis v1.0.6 does not check its header: a channel count of 0 and a bad end granule crashed the CLI with a stack trace, and a sample rate of 0 gave "longer than 30 min" for a 1 s file.
- go-mp3 reads any valid frame header: two joined files of different rates gave the wrong length.
- The 30 min limit counted time, not samples: 28 min of 192 kHz silence in a 4.4 MB FLAC used 7.3 to 8.1 GB in three runs.
- The CLI printed a flag error twice, exited 2 for `-h` and dropped the Fit warnings when no step was left.
- The order of the Ogg checks matters: with the EOF check before the length check, a read that gives data and EOF together passes the limit.
- The FLAC loop has no progress check; it ends only because mewkiz/flac reads the frame sync code first (frame/frame.go:230).

Lean proves 75 theorems with no `sorry` (62 in the first model; 13 more for the linear-time Viterbi pass): the weighted median is in any interval that holds more than half of the time (so a few short notes cannot move a melody, issue #3); the octave fold ends in range for every integer when the range is 24 indexes wide or more; the 5 ms grid never drifts more than 2 ms from the true time; a long note splits into pieces of 1 to 1275 ms that add up; the Viterbi search finds the best path. The proof that the octave loops end also showed how long they run: one step per octave, so MIDI 2^38 took about 90 s in `Encode` (now one division, `octavesInto`; Lean proves that it gives the result of the loop for every integer).

Two more specs check the speed and memory work. `Workers` models `inBlocks`: each frame is processed exactly once, every run ends, and no two workers share a buffer. Each worker writes only the results of its own frames, so they do not depend on the order of the workers. `Stream` models the FromPCM stages over a stream of frames: the spectra can stream, but the silence floor, the onset peaks and the drum peaks use the largest value of the whole input, and the Viterbi search, the repeat split and fixSpikes need a whole voiced run, note or rest. So FromPCM keeps its frame grids; see ADR 0003.

The ties to the code (2026-12-26) found no difference between the models and the Go code:

- The Lean vectors (1,131 for `Fit`, 494 for `Encode`, 940 for `viterbi`) give the Go output, also on 386. 380 of the `viterbi` grids have more than one best path, and the float64 Go code breaks each tie as the integer model does. The 258 grids in units of the jump cost catch a change of the tie rule in the forward pass or in the last compare, which no other test catches.
- The CLI graph has 124 states and 53 paths. The Go test runs 46 of them. The others need one of 3 steps that the test cannot take, and the test names them: no step and no warning from `Fit` (`Fit` drops a pitched note only with a warning), an error from `midi.Write` (it fails only past 74.5 h), and a write that fails after some bytes (a full disk).
- TLC rejects each of the 9 past bugs put back. The bug of the 30 min limit needed a new invariant, `SamplesBounded`: the old invariants compare with `Cap(rate)`, so they also hold for the old `Cap`.
- States that TLC finds: CLI 124, DecodeFLAC 1,608, DecodeMP3 5,254, DecodeOgg 98, Stream 64,042, Workers 4,908 (the same with v1.8.0 of 2026-12-31 and v1.7.4).

## Consequences

- The decoder specs model a library call that returns. A call that never returns, or a fatal error in it, is not in the model: oggvorbis v1.0.6 can do both on a crafted file (issue #28). A caller that decodes untrusted files must do it in a child process with a time and memory limit.
- The specs use small domains: they show that the loop logic is right for those sizes. The Lean model uses unbounded integers and does not model Go integer overflow. Because of this, `octavesInto` is exact for every int except the lowest 141 values in opendisplay and the lowest 72 in rtttl, where the subtraction wraps: there the pitch class is wrong but the note stays in range. FromMIDI and FromPCM give 0 to 127.
- The vectors and `CLI.dot` are generated files. Change the model, write them again with the commands above, then review the diff. Never edit them by hand, and never edit a replay test to hide a difference.
- A seam in `decode.go` (an interface for each decoder library, about 30 lines, plus a fake library and a replay test for each spec) would let a Go test replay the decoder graphs. It would find a difference between a spec and its loop, such as the order of the checks. It would not find a broken library promise, the cause of the past decoder bugs, because the fake keeps the promises of the spec. The DecodeMP3 graph would need a smaller config. We do not add the seam now.
- When a decoder loop or the CLI exit path changes, change its spec in the same commit. When `Fit`, `Encode` or `viterbi` changes, change the model or say in the commit why the proofs still hold.
- CI runs TLC (tla2tools 1.7.4) on every spec in `docs/tla` and Lean on `Piezotone.lean` (the version in `docs/lean/lean-toolchain`), in the job `formal` on Linux. The check of `CLI.dot` compares bytes, so the file must come from the TLC build that CI runs. The job checks the SHA-256 of tla2tools and of the Lean archive. We do not use TLC v1.8.0: upstream replaces its jar after each push to the master branch, so the checksum in CI was wrong three times in nine days. v1.7.4 is the last release whose jar stays the same. It finds the same states and rejects the same past bugs. Its `CLI.dot` has no tooltips and has an extra edge from each state to itself. Before 2026-12-23, CI did not run them.
- The job `formal` also runs `TestExpm1IsMonotoneOnEveryShortLogValue`, because `go test ./...` skips it without `SLOW_TESTS=1` (13.9 of 21.9 s). It checks a promise of the Go standard library: `math.Expm1` never falls on the 1.1e9 float32 values that `percussiveFlux` can give it. The night run also runs it on arm64: the Go compiler fuses multiply and add there, so the bits differ from amd64. A 386 build gives the bits of amd64.
- Found and left open: a closed stdout pipe ends the CLI with SIGPIPE, exit 141 and no message; the CLI model does not include it.

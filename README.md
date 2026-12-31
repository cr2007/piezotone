<p align="center"><picture><source media="(prefers-color-scheme: dark)" srcset="https://github.com/cr2007/piezotone/raw/main/docs/img/banner-dark.png"><img src="https://github.com/cr2007/piezotone/raw/main/docs/img/banner-light.png" alt="Banner: a brass piezo disc with its red lead bent into a stepped melody, beside the name piezotone." width="100%"></picture></p>
<p align="center"><sub>The red lead is bent into the first two lines of Amazing Grace, as piezotone writes them.</sub></p>

piezotone turns a MIDI or audio file into a melody for a piezo buzzer, for example on an
OpenDisplay e-paper display or an Arduino. It is a Go command and library. It reads MIDI, WAV, MP3,
FLAC and Ogg Vorbis. It writes OpenDisplay melody notation, an RTTTL ringtone or one-voice MIDI.

```sh
go install github.com/cr2007/piezotone/cmd/piezotone@latest
```

In a clone of this repository (`git clone https://github.com/cr2007/piezotone`),
`cmd/piezotone/testdata/in/tune.wav` is a synthetic tune:
C5 D5 E5 E5, a rest, then G5 F5 E5 D5 C5. A quieter C3 and G3 drone plays under it, and in each
note the third partial is louder than the fundamental. piezotone writes back the nine notes, the
rest and a short gap between the two E5 notes:

```console
$ piezotone cmd/piezotone/testdata/in/tune.wav
C5:300 D5:300 E5:305 R:5 E5:300 R:190 G5:900 F5:250 E5:250 D5:250 C5:750
```

Each token is a note and its length in ms, in the notation of `opendisplay buzz -melody` from
[go-opendisplay](https://github.com/cr2007/go-opendisplay). `R` is a rest; the 5 ms rest lets the
buzzer strike the repeated E5 again. Play it with
`opendisplay buzz -melody "$(piezotone cmd/piezotone/testdata/in/tune.wav)"`, or add
`-format rtttl` for a ringtone.

The output has one voice, because a buzzer plays one square-wave tone at a time. It keeps the pitch
and the rhythm and loses the timbre. In a MIDI file, a chord becomes its highest note. In audio,
piezotone follows the loudest voice, so a mix with no clear lead gives a poor melody.
[Limits](#limits) gives the other limits.

## How it works

From a MIDI file, piezotone takes the tune: a track named like a lead (for example "Vocal" or
"Melody") with at least 20 notes, else the busiest part that plays one note at a time above middle
C, else the part with the most notes. It skips the drums on channel 9 (10 in General MIDI
numbering). When notes overlap, the highest note sounds. Use `-track` and `-channel` to pick another
part.

From audio, piezotone sums the spectrum at the partials of each semitone, every 10 ms (harmonic
summation). A smooth path (Viterbi) then follows the loudest voice. This keeps the melody over a
quieter backing chord or bass. Then it cuts the pitch track into notes:

- a note starts at its attack, also when a singer slides up into it;
- a repeated note starts again when the energy at its partials rises again;
- a partial taken as a note (an octave or a twelfth too high) gets the right pitch.

With `-drums` (audio only), a harmonic/percussive split finds the drum hits. A hit strikes a held
note again, and a hit in a rest becomes a short high tick.

Both paths give note events, `piezotone.Note{MIDI, Start, Duration}`. `MIDI` is a MIDI note number
(69 is A4, 440 Hz) or `piezotone.Rest`. An output profile then writes the notes for a device or a
format.

Each design decision, with its sources and its evidence, is an ADR in [docs/adr](docs/adr). For
example, [ADR 0003](docs/adr/0003-audio-melody.md) gives the audio method after Klapuri (2006) and
Salamon and Gomez (2012).

## Output formats

| `-format` | Package | Output | Example from `tune.wav` |
|-----------|---------|--------|-------------------------|
| `opendisplay` (default) | `opendisplay` | The melody notation of `opendisplay buzz -melody` from [go-opendisplay](https://github.com/cr2007/go-opendisplay) | `C5:300 D5:300 E5:305 R:5 ...` |
| `rtttl` | `rtttl` | A Nokia RTTTL ringtone, octaves 4 to 7 | `tune:d=16,o=5,b=50:c,d,e,e,32p.,8g.,32f.,32e.,32d.,8c` |
| `midi` | `midi` | A standard MIDI file (type 0) with one voice | binary; use `-o FILE` |

The `opendisplay` profile fits the notes to the buzzer: 403 to 11840 Hz, 5 ms steps, at most
1275 ms per note. `opendisplay buzz` plays a long melody as several frames. `-max-notes` cuts it
for an older CLI that sends one frame.

The `rtttl` profile picks the tempo that fits the note lengths best. The format is in the
[mobilefish.com RTTTL specification](https://www.mobilefish.com/tutorials/rtttl/rtttl_quickguide_specification.html).

The melody has no volume. On an OpenDisplay, the buzzer volume is the duty cycle in the device
config (`duty_percent`; 50% is the loudest). Set it with `opendisplay volume -set PERCENT`.

## How good is it

A benchmark renders 7 public-domain tunes from MIDI (melody, harmony, pad, bass, drums) and scores
the notes against the MIDI melody with [mir_eval](https://github.com/mir-evaluation/mir_eval)
(onset within 50 ms, pitch within 50 cents).

| Mix | Note F-measure | Pitch correct (frames) |
|-----|----------------|------------------------|
| Lead clearly on top | 0.83 | 94% |
| Lead as loud as the backing | 0.52 | 59% |

A blind listening test on 2026-11-24 used a phone ringtone with a sung lead, harmony and sparse
drums. The listener rated the output of that version 76 of 100 without `-drums` and 89 with it. For
a song with a steady hi-hat, the listener preferred the output without `-drums` (86 against 32).

piezotone was tested on one OpenDisplay e-paper display (800 x 480, black and white, firmware
2.27.1) with go-opendisplay, at duty 10%. A microphone measured that display at duty 30%. All 59
semitones from G#4 (415 Hz) to F#9 (11.8 kHz) play within 1.2 cents of equal temperament (mean
0.4 cents). Note starts are within 10 ms of the plan in a 29 s scale, and within 30 ms in a song of
2 frames.

## Limits

Speech, noise and drums have no stable pitch, so they give no melody. `-drums` uses drum hits for
rhythm only. On such input, piezotone stops with a "found no notes" message, for example on 3 s of
white noise:

```console
$ ffmpeg -loglevel error -f lavfi -i anoisesrc=d=3:a=0.3:seed=1 -ac 1 noise.wav
$ piezotone noise.wav
piezotone: found no notes in 3.0 s of audio: peak -10.5 dBFS, RMS -15.2 dBFS, 0% voiced frames, best pitch contrast 2.2 (voicing 3.0)
Speech, noise and drums have no stable pitch.
For a rough pitch, try -voicing 2.5 to 2.
A piezo plays square-wave tones only.
```

The pitch contrast is how many times stronger the best pitch is than the mean pitch. A clear tone
usually gives 5 or more. White noise stays below 3 at a sample rate of 11 kHz or more. For a rough pitch, try `-voicing 2.5` to `2`.

Each note is a whole semitone. The OpenDisplay buzzer can play quarter tones, but piezotone does
not write them.

Audio can be at most 30 min long. Above 48 kHz, the limit is 30 min of 48 kHz samples (86.4
million): 15 min at 96 kHz. The memory grows with the samples: about 40 MB for each minute at
44.1 kHz. A compressed file can hold hours of silence in a few MB, so piezotone stops longer audio
with an error. An Ogg Vorbis file with more than 8 channels has a shorter limit.

Do you decode files from people you do not trust? Do it in a child process with a time limit and a
memory limit: a crafted Ogg Vorbis file can stop the whole process (issue #28).

## Command flags

```sh
piezotone [flags] FILE
```

| Flag | Default | Use |
|------|---------|-----|
| `-format` | `opendisplay` | `opendisplay`, `rtttl` or `midi` |
| `-o FILE` | stdout | write the output to FILE |
| `-track N`, `-channel N` | `-1` (any) | MIDI: the track and channel to play. When both are -1, piezotone picks the tune. With `-track` alone, all channels of the track play, also the drums on channel 9 |
| `-voicing V` | `3` | audio: the pitch contrast a frame needs; a lower value finds more notes |
| `-min-note MS` | `60` | audio: the shortest note |
| `-drums` | off | audio: strike held notes again on drum hits and tick on hits in rests; good for sparse drums, too busy for a steady hi-hat |
| `-max-notes N` | `0` (keep all) | opendisplay: cut at N notes and 30 s, for an opendisplay CLI that sends one frame (104 notes in an encrypted session, 119 plain) |
| `-name NAME` | file name | rtttl: the tune name, at most 10 bytes (10 ASCII characters) |

FILE is a regular file of at most 2 GiB, not a pipe or a device. Warnings go to stderr, for example
`piezotone: moved the melody up by 2 octave(s) into 403 to 11840 Hz`. The exit status is 0 for
success and 2 for an error.

`-format midi` writes binary data. Use `-o FILE` for it. Use `$(piezotone ...)` only with the text
formats (`opendisplay`, `rtttl`).

## Library

```go
// ringtone returns an RTTTL ringtone for a WAV, MP3, FLAC or Ogg Vorbis file.
func ringtone(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	samples, rate, err := piezotone.Decode(data)
	if err != nil {
		return "", err
	}
	notes, err := piezotone.FromPCM(samples, rate, piezotone.PCMOptions{})
	if err != nil {
		return "", err // a *piezotone.NoNotesError says why
	}
	tune, warnings := rtttl.Encode(notes, rtttl.Options{Name: "tune"})
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, w)
	}
	return tune, nil
}
```

For `tune.wav` it returns `tune:d=16,o=5,b=50:c,d,e,e,32p.,8g.,32f.,32e.,32d.,8c`. When the audio
has no notes, `errors.As` gives a `*piezotone.NoNotesError`: `Seconds`, `RMSDB`, `Voiced` and
`BestContrast` tell why. Use `piezotone.FromMIDI` for MIDI files and `piezotone.IsMIDI` to tell the
two apart. The API is on [pkg.go.dev](https://pkg.go.dev/github.com/cr2007/piezotone).

## Decoders

piezotone finds the input format from the first bytes of the file, not from the file name.

| Input | Decoder | License |
|-------|---------|---------|
| MIDI (SMF type 0 and 1) | own reader and writer, standard library only | this repository |
| WAV (integer PCM 8 to 32 bit, float 32 and 64 bit) | own reader, standard library only | this repository |
| MP3 (MPEG-1/2 Layer III) | [github.com/tphakala/go-mp3](https://github.com/tphakala/go-mp3) | MIT |
| FLAC | [github.com/mewkiz/flac](https://github.com/mewkiz/flac) | Unlicense |
| Ogg Vorbis | [github.com/jfreymuth/oggvorbis](https://github.com/jfreymuth/oggvorbis) | MIT |

[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) lists all linked modules. piezotone has no cgo, so
it builds for any Go target with `CGO_ENABLED=0`.

## Tests

```sh
go test ./...
```

- The audio tests synthesize a reference melody (sine and square waves, 44.1 and 48 kHz, WAV and
  MP3) and want a note F-measure of 1.0. With ffmpeg installed, they also check FLAC, Ogg Vorbis
  and LAME MP3 files.
- `TestGolden` runs the CLI in each output format on the synthetic MIDI, WAV, MP3, FLAC and Ogg
  Vorbis files in `cmd/piezotone/testdata/in`. It compares the output byte for byte. When
  a change should change the output, run `go test ./cmd/piezotone -run Golden -update` and review
  the diff. `go run testdata/gen.go` in `cmd/piezotone` writes the inputs again (it needs ffmpeg).
- The fuzz tests cover the parsers and the output formats, for example
  `go test -fuzz FuzzFromMIDI -fuzztime 60s .`
- `go test -run '^$' -bench FromPCM .` times 26 s of audio: about 0.03 s, or 0.08 s with
  drums, on a laptop. FromPCM, and Decode for an MP3, use up to GOMAXPROCS threads.
- CI also runs the formal checks of [ADR 0007](docs/adr/0007-formal-checks.md). The TLA+ specs in
  `docs/tla` model the decoder loops and the CLI end states. The Lean proofs in `docs/lean` cover
  the integer parts of `opendisplay.Fit`, `rtttl.Encode` and the Viterbi search.

## Agent skill

`skills/piezotone/SKILL.md` teaches a coding agent (for example Claude Code) how to use piezotone:
which output format to pick, which inputs work, and how to read the "found no notes" message.
Install it for Claude Code by copying the folder into your skills directory:

```sh
mkdir -p ~/.claude/skills && cp -r skills/piezotone ~/.claude/skills/
```

## License

MIT. See [LICENSE](LICENSE).

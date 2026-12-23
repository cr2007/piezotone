# 6. Write RTTTL by the mobilefish.com specification

Status: accepted, 2026-11 (commits 13a2080, f5520f0)

## Context

RTTTL (Nokia Ring Tone Text Transfer Language) has no single standard. Players differ in the octave range, the tempos and the meaning of a beat.

## Decision

- Follow the RTTTL specification at https://www.mobilefish.com/tutorials/rtttl/rtttl_quickguide_specification.html: the three sections, the durations 1 to 32, the octaves 4 to 7 (octave 4: A is 440 Hz), the allowed tempos, the dot after the octave, and a name of at most 10 characters. A beat is a quarter note, as in common RTTTL players. The package doc names the source.
- Pitch: move the melody by the fewest whole octaves that put its duration-weighted median note in octaves 4 to 7, as opendisplay.Fit does (docs/adr/0005). Then fold each note that is still out by octaves. The first rule took the shift that put the most notes in range, so a few short low notes could move a whole tune up (issue #3).
- Length: each note gets the nearest RTTTL length, at least a 32nd note. RTTTL has no tie, so a note longer than a dotted whole note plays again for each piece. This is a limit of the format.
- Tempo: with BPM 0, take the allowed tempo with the smallest total time error. Each extra piece costs 100 ms, so that a fast tempo does not win by cutting long notes.
- The default duration and octave in the header are the most common ones.
- Name: drop colons (the section mark) and control characters (C0, DEL and C1). The CLI uses the input file name as the default name, and a file name can hold escape codes, for example ESC [ 2 J, which clears the terminal. Invalid UTF-8 bytes stay. When a removal puts two bytes together that form a C1 control, for example 0xC2 and 0x85, drop that control too.

## Evidence

- `TestEncodeSpecExample` writes the JingleBell example of the specification byte for byte, also when it must find the tempo itself.
- `TestEncodeShortLowNotesDoNotMoveALongMainNote`: a 4 s C5 stays in octave 5 when 300 ms of C2, D2 and E2 follow it. With the first rule it played as C7.
- The golden tune (octave 5 with one C3) now stays in octave 5, and only the C3 folds up. The first rule moved the whole tune to octave 6.
- `TestEncodeNameDropsControlCharacters`: the name "a ESC [8m LF b NEL" gives "a[8mb", and "x 0xC2 : 0x85 y" gives "xy". `FuzzEncode` fails when the name section holds a control character.
- Tests: `rtttl_test.go`, `FuzzEncode`, the golden tests.

## Consequences

- RTTTL and opendisplay use the same octave rule. Their ranges differ, so the two outputs can still differ in octave.

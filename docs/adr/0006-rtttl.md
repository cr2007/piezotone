# 6. Write RTTTL by the mobilefish.com specification

Status: accepted, 2026-11 (commits 13a2080, f5520f0)

## Context

RTTTL (Nokia Ring Tone Text Transfer Language) has no single standard. Players differ in the octave range, the tempos and the meaning of a beat.

## Decision

- Follow the RTTTL specification at https://www.mobilefish.com/tutorials/rtttl/rtttl_quickguide_specification.html: the three sections, the durations 1 to 32, the octaves 4 to 7 (octave 4: A is 440 Hz), the allowed tempos, the dot after the octave, and a name of at most 10 characters. A beat is a quarter note, as in common RTTTL players. The package doc names the source.
- Pitch: move the melody by the one octave shift that puts the most notes in octaves 4 to 7, the smallest shift first at a tie, so that the melody keeps its shape. Then fold each note that is still out by octaves.
- Length: each note gets the nearest RTTTL length, at least a 32nd note. RTTTL has no tie, so a note longer than a dotted whole note plays again for each piece. This is a limit of the format.
- Tempo: with BPM 0, take the allowed tempo with the smallest total time error. Each extra piece costs 100 ms, so that a fast tempo does not win by cutting long notes.
- The default duration and octave in the header are the most common ones.

## Evidence

- `TestEncodeSpecExample` writes the JingleBell example of the specification byte for byte, also when it must find the tempo itself.
- Tests: `rtttl_test.go`, `FuzzEncode`, the golden tests.

## Consequences

- The octave rule differs from opendisplay.Fit (docs/adr/0005), which moved to the duration-weighted median because one short low note could move a whole tune. Issue #3 asks for the same change here.

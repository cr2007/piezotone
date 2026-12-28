# 5. Fit a melody to the OpenDisplay buzzer

Status: accepted, 2026-11 (commits 830f545, 32b1ac6, 49df504)

## Context

The OpenDisplay firmware 2.x buzzer plays indexes 117 to 234 (403 Hz to 11840 Hz, 24 per octave), in steps of 5 ms units, at most 1275 ms per step, at most 104 steps in one frame of an encrypted session, and it stops one play after 30 s. Source: go-opendisplay docs/research.md section 5 (frequency table 5.2, duration 5.3, steps per frame 5.4 and 5.9, waveform 5.7), from firmware src/buzzer_control.cpp.

## Decision

`Fit`:

1. Pitch: move the melody by the fewest whole octaves that put its duration-weighted median note in range. Then fold each note that is still out by octaves. The old rule took the shift that put the most notes in range, so one short low note could move a whole tune up two more octaves.
2. Time: round each note boundary (not each length) to the 5 ms grid, so that the errors do not add up. The part of a duration below 1 ms goes to the next note. Drop a note that rounds to 0 ms. Merge rests. Put a 5 ms rest between two equal notes so that both sound. Remove the rests at the start and the end.
3. Split a note longer than 1275 ms. Cut the melody at `MaxNotes` steps or `MaxMS`.

- `noteName` writes index 6 as C0. An index below 6 is written as a number: the go-opendisplay parser takes a raw index too. The test parser follows `payload.NoteToIndex` of go-opendisplay, so the module does not import go-opendisplay.
- The CLI keeps all notes by default (`-max-notes 0`), because `opendisplay buzz` sends a long melody as several frames.

## Evidence

- Device, 2026-12-02 (volume 30, local `piezo-sweep` skill): a 29 s scale with no rests, mean error 0.3 cents, onsets within 10 ms, no drift. Equal notes with a 5 to 40 ms gap all dip 9 to 13 dB, so the 5 ms gap keeps them apart. POP909 song 003 through the CLI (25 s, 2 frames): mean 1.5 cents, onsets within 30 ms. A sweep of the 59 semitones from G#4 to F#9 at volume 30: within 1.2 cents, mean 0.4 cents.
- Tests: `opendisplay_test.go`, `TestRunNoCutByDefault`, the golden tests.

## Consequences

- High notes screech on the buzzer. Do not move a melody up only to make it louder.
- A whole-octave shift for melodies that fit already waits for blind listening ratings.

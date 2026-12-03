# 1. Pick the melody part of a MIDI file by rules

Status: accepted, 2026-12-03 (commit 524cc94)

## Context

When `MIDIOptions` has Track and Channel -1, FromMIDI must play one part (one track and channel pair). The old rule took the part with the most notes. In popular songs that part is mostly an accompaniment.

## Decision

Take the part with the most notes that passes the first rule that any part passes:

1. not drums, at least 20 notes, and a track name that contains "vocal", "voice", "melody", "lead", "sing" or "vox" (any case);
2. not drums, at least 20 notes, one note at a time for at least 90% of its sounding time, and a mean key of at least 60 (middle C);
3. not drums;
4. any part.

- Drums are General MIDI channel 10 (9 when counted from 0). Their notes are drum sounds, not pitches.
- "One note at a time" is the share of the sounding time of the part in which exactly one of its notes sounds.
- At equal note counts, the lower track wins, then the lower channel, so that the pick does not depend on map order.

The features follow Rizo et al., "A Pattern Recognition Approach for Melody Track Selection in MIDI Files", ISMIR 2006 (polyphony rate, mean pitch).

## Evidence

- Lakh MIDI, 1200 songs with a named lead: rule 2 alone finds the lead in 59%, rule 3 (the old pick) in 3%.
- POP909 (Wang et al., ISMIR 2020), 909 songs with the track names removed: the pick plays the hand-made MELODY track in 93.9% (93.2% on the tuning half, 94.7% on the test half). The old rule: 0.1%.
- Rejected: a limit of 95% one note at a time. The Lakh score drops from 58.7% to 56.9%.
- Tests: `TestFromMIDIPicksTheTune`, `TestFromMIDIPickTieGoesToTheLowerTrack`.

## Consequences

- A tune in chords with no lead name falls to rule 3.
- A change to a rule needs the POP909 and Lakh runs of the local `reference-check` skill.

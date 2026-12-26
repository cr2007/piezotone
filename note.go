// Package piezotone turns MIDI and one-voice audio into note events for a
// piezo buzzer. The core knows no device. The packages rtttl, midi and
// opendisplay write the notes in an output format.
package piezotone

import (
	"math"
	"time"
)

// Rest is the MIDI value of a note that plays no tone.
const Rest = -1

// Note is one step of a melody: a MIDI note number (69 is A4, 440 Hz) or
// Rest, its start time and its duration. A melody has no gaps: each note
// starts where the note before it ends.
type Note struct {
	MIDI     int
	Start    time.Duration
	Duration time.Duration
}

// MIDIHz is the frequency of a MIDI note number in equal temperament.
func MIDIHz(m int) float64 { return 440 * math.Pow(2, float64(m-69)/12) }

// midiOf returns the MIDI note number of the frequency hz, with a fraction.
func midiOf(hz float64) float64 { return 69 + 12*math.Log2(hz/440) }

// A step is one note or rest of a melody before [timed]: its MIDI note
// number or [Rest], and its length in ms.
type step struct{ midi, ms int }

// timed returns steps as notes. Each note starts where the note before it ends.
func timed(steps []step) []Note {
	out := make([]Note, len(steps))
	var t time.Duration
	for i, s := range steps {
		d := time.Duration(s.ms) * time.Millisecond
		out[i] = Note{MIDI: s.midi, Start: t, Duration: d}
		t += d
	}
	return out
}

// MaxMelody is the longest melody that rtttl.Encode and opendisplay.Fit
// write: 24 h, the latest event time that [FromMIDI] accepts. They cut a
// longer melody, so that the work and the output have a bound.
const MaxMelody = 24 * time.Hour

// Cut returns the first d of the melody notes, by their durations. It drops
// the notes after d and shortens the note that ends after d. It reports
// whether it changed the melody. It does not change notes.
func Cut(notes []Note, d time.Duration) ([]Note, bool) {
	var t time.Duration
	for i, n := range notes {
		if n.Duration > d-t {
			out := notes[:i:i]
			if n.Duration = d - t; n.Duration > 0 {
				out = append(out, n)
			}
			return out, true
		}
		t += max(n.Duration, 0)
	}
	return notes, false
}

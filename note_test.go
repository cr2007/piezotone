package piezotone

import (
	"math"
	"slices"
	"testing"
	"time"
)

func TestMIDIHzIs440ForA4AndDoublesEachOctave(t *testing.T) {
	if MIDIHz(69) != 440 || MIDIHz(81) != 880 || MIDIHz(57) != 220 {
		t.Error("A4 is not 440 Hz, or an octave is not 2 times the frequency")
	}
}

func TestCut(t *testing.T) {
	h := time.Hour
	tests := []struct {
		name    string
		in      []Note
		want    []Note
		changed bool
	}{
		{"shorter melody stays", []Note{{MIDI: 60, Duration: h}}, []Note{{MIDI: 60, Duration: h}}, false},
		{"melody of exactly d stays", []Note{{MIDI: 60, Duration: h}, {MIDI: 62, Duration: 0}}, []Note{{MIDI: 60, Duration: h}, {MIDI: 62, Duration: 0}}, false},
		{"note across d gets shorter", []Note{{MIDI: 60, Duration: h}, {MIDI: Rest, Duration: h}, {MIDI: 62, Duration: h}}, []Note{{MIDI: 60, Duration: h}, {MIDI: Rest, Duration: h / 2}}, true},
		{"note that starts at d goes", []Note{{MIDI: 60, Duration: 3 * h / 2}, {MIDI: 62, Duration: h}}, []Note{{MIDI: 60, Duration: 3 * h / 2}}, true},
		{"sum past MaxInt64 does not wrap", []Note{{MIDI: 60, Duration: math.MaxInt64}, {MIDI: 62, Duration: math.MaxInt64}}, []Note{{MIDI: 60, Duration: 3 * h / 2}}, true},
		{"a melody that ends exactly at d stays", []Note{{MIDI: 60, Duration: h}, {MIDI: 62, Duration: h / 2}}, []Note{{MIDI: 60, Duration: h}, {MIDI: 62, Duration: h / 2}}, false},
		{"the durations of all notes before add up", []Note{{MIDI: 60, Duration: h / 2}, {MIDI: 62, Duration: h / 2}, {MIDI: 64, Duration: h}}, []Note{{MIDI: 60, Duration: h / 2}, {MIDI: 62, Duration: h / 2}, {MIDI: 64, Duration: h / 2}}, true},
		{"negative duration adds no time", []Note{{MIDI: 60, Duration: -h}, {MIDI: 62, Duration: 2 * h}}, []Note{{MIDI: 60, Duration: -h}, {MIDI: 62, Duration: 3 * h / 2}}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := slices.Clone(tc.in)
			got, changed := Cut(in, 3*h/2)
			if !slices.Equal(got, tc.want) || changed != tc.changed {
				t.Errorf("got %v, %v; want %v, %v", got, changed, tc.want, tc.changed)
			}
			if !slices.Equal(in, tc.in) {
				t.Errorf("Cut changed its input to %v", in)
			}
		})
	}
}

// checkMelody fails t when a note does not start where the note before it
// ends, has no length, or is not Rest or a MIDI key from 0 to 127.
func checkMelody(t *testing.T, notes []Note) {
	t.Helper()
	var end int64
	for i, n := range notes {
		if n.Start.Nanoseconds() != end || n.Duration <= 0 || n.MIDI != Rest && (n.MIDI < 0 || n.MIDI > 127) {
			t.Fatalf("note %d is bad: %+v (previous note ends at %d ns)", i, n, end)
		}
		end += n.Duration.Nanoseconds()
	}
}

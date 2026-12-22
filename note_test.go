package piezotone

import (
	"testing"
)

func TestMIDIHzIs440ForA4AndDoublesEachOctave(t *testing.T) {
	if MIDIHz(69) != 440 || MIDIHz(81) != 880 || MIDIHz(57) != 220 {
		t.Error("A4 is not 440 Hz, or an octave is not 2 times the frequency")
	}
}

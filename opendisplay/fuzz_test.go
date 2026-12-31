package opendisplay

import (
	"testing"
	"time"

	"github.com/cr2007/piezotone"
)

// FuzzFit reads each 3 bytes of b as a note: the MIDI key plus 1 modulo 129
// (0 is a rest), then the length in ms in 2 bytes.
func FuzzFit(f *testing.F) {
	f.Add([]byte{70, 0, 200, 0, 0, 50, 70, 0, 7}, 0)
	f.Add([]byte{1, 255, 255, 128, 0, 1}, 3)
	f.Fuzz(func(t *testing.T, b []byte, maxNotes int) {
		var notes []piezotone.Note
		var in []Step
		for ; len(b) >= 3; b = b[3:] {
			m, ms := int(b[0]%129)-1, int(b[1])<<8|int(b[2])
			notes = append(notes, piezotone.Note{MIDI: m, Duration: time.Duration(ms) * time.Millisecond})
			in = append(in, Step{Index: MIDIIndex(m), Rest: m == piezotone.Rest, MS: ms})
		}
		checkShiftIntoRangeMatchesTheOldCode(t, in)
		steps, _ := Fit(notes, FitOptions{MaxNotes: maxNotes % (MaxNotesSealed + 1)})
		if len(steps) > 0 && (steps[0].Rest || steps[len(steps)-1].Rest) {
			t.Fatalf("rest at an end: %v", steps)
		}
		checkPlayable(t, steps)
	})
}

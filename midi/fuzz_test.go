package midi

import (
	"bytes"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/cr2007/piezotone"
)

// FuzzWriteRoundTrip reads each 3 bytes of b as a note: the MIDI key plus 1
// modulo 129 (0 is a rest), then the length in ms in 2 bytes. The seeds check
// that a repeated note stays two notes, that keys 0 and 127 are notes, not
// silence, and that 40 rests of 65 s are one delta time of 4 bytes. The file,
// with the rest before its first note, stops before [piezotone.MaxMelody], the
// limit of the reader.
func FuzzWriteRoundTrip(f *testing.F) {
	f.Add([]byte{70, 0, 200, 0, 0, 50, 70, 0, 7})
	f.Add([]byte{70, 0, 250, 0, 0, 100, 73, 1, 144, 73, 0, 5})
	f.Add([]byte{1, 0, 100, 128, 0, 100})
	f.Add(slices.Concat([]byte{70, 0, 200}, bytes.Repeat([]byte{0, 255, 255}, 40), []byte{70, 0, 7}))
	f.Add(slices.Concat([]byte{0, 255, 255}, bytes.Repeat([]byte{70, 255, 255}, 1400)))
	f.Fuzz(func(t *testing.T, b []byte) {
		// Step 1: Make the notes, and the melody that must come back.
		var in, want []piezotone.Note
		var at, written time.Duration
		const longestNote = math.MaxUint16 * time.Millisecond
		for ; len(b) >= 3 && written <= piezotone.MaxMelody-longestNote; b = b[3:] {
			n := piezotone.Note{MIDI: int(b[0]%129) - 1, Start: at, Duration: time.Duration(int(b[1])<<8|int(b[2])) * time.Millisecond}
			if n.Duration == 0 {
				continue
			}
			in = append(in, n)
			written += n.Duration
			last := len(want) - 1
			switch {
			case n.MIDI != piezotone.Rest:
				want = append(want, n)
			case last < 0:
				continue
			case want[last].MIDI == piezotone.Rest:
				want[last].Duration += n.Duration
			default:
				want = append(want, n)
			}
			at += n.Duration
		}
		if last := len(want) - 1; last >= 0 && want[last].MIDI == piezotone.Rest {
			want = want[:last]
		}
		// Step 2: Write the notes, read the file back and compare.
		var w bytes.Buffer
		if err := Write(&w, in); err != nil {
			t.Fatal(err)
		}
		got, err := piezotone.FromMIDI(&w, piezotone.MIDIOptions{Track: -1, Channel: -1})
		if (err != nil) != (len(want) == 0) || !slices.Equal(got, want) {
			t.Fatalf("read back %v, %v; want %v, and an error only without a note", got, err, want)
		}
	})
}

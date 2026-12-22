package midi

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/cr2007/piezotone"
)

func FuzzWriteRoundTrip(f *testing.F) {
	f.Add([]byte{69, 0, 200, 128, 0, 50, 69, 0, 7})
	f.Fuzz(func(t *testing.T, b []byte) {
		// Step 1: Turn each 3 bytes into a note of 1 ms or more.
		var in []piezotone.Note
		for ; len(b) >= 3; b = b[3:] {
			m := int(b[0] % 129)
			if m == 128 {
				m = piezotone.Rest
			}
			if ms := int(b[1])<<8 | int(b[2]); ms > 0 {
				in = append(in, piezotone.Note{MIDI: m, Duration: time.Duration(ms) * time.Millisecond})
			}
		}
		// Step 2: Write the notes.
		var w bytes.Buffer
		if err := Write(&w, in); err != nil {
			t.Fatal(err)
		}
		// Step 3: Drop the outer rests and join the rests that touch.
		for len(in) > 0 && in[0].MIDI == piezotone.Rest {
			in = in[1:]
		}
		for len(in) > 0 && in[len(in)-1].MIDI == piezotone.Rest {
			in = in[:len(in)-1]
		}
		var wantRestsJoined []piezotone.Note
		var at time.Duration
		for _, n := range in {
			restAfterRest := len(wantRestsJoined) > 0 && n.MIDI == piezotone.Rest && wantRestsJoined[len(wantRestsJoined)-1].MIDI == piezotone.Rest
			if restAfterRest {
				wantRestsJoined[len(wantRestsJoined)-1].Duration += n.Duration
			} else {
				wantRestsJoined = append(wantRestsJoined, piezotone.Note{MIDI: n.MIDI, Start: at, Duration: n.Duration})
			}
			at += n.Duration
		}
		// Step 4: Read the file back and compare.
		got, err := piezotone.FromMIDI(&w, piezotone.MIDIOptions{Track: -1, Channel: -1})
		if len(wantRestsJoined) == 0 {
			if err == nil {
				t.Fatalf("no notes written, read %v", got)
			}
			return
		}
		if err != nil || !slices.Equal(got, wantRestsJoined) {
			t.Fatalf("read back %v, %v; want %v", got, err, wantRestsJoined)
		}
	})
}

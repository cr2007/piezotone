package midi

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	gm "gitlab.com/gomidi/midi/v2"
	"gitlab.com/gomidi/midi/v2/smf"

	"github.com/cr2007/piezotone"
)

// gomidiWrite returns the file that gomidi writes for notes by the rules of
// [Write]. It is the reference for Write.
func gomidiWrite(t *testing.T, notes []piezotone.Note) []byte {
	t.Helper()
	// Step 1: Make the track.
	var tr smf.Track
	tr.Add(0, smf.MetaTempo(60))
	var restTicks uint32
	for _, n := range notes {
		ms := uint32(n.Duration.Milliseconds())
		if n.MIDI < 0 || n.MIDI > 127 {
			restTicks += ms
			continue
		}
		tr.Add(restTicks, gm.NoteOn(0, uint8(n.MIDI), 100))
		tr.Add(ms, gm.NoteOff(0, uint8(n.MIDI)))
		restTicks = 0
	}
	tr.Close(restTicks)
	// Step 2: Write the file.
	s := smf.New()
	s.TimeFormat = smf.MetricTicks(1000)
	if err := s.Add(tr); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := s.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestWriteGivesTheBytesOfGomidi(t *testing.T) {
	r := rand.New(rand.NewPCG(15, 16))
	for trial := range 2000 {
		var in []piezotone.Note
		for range r.IntN(20) {
			d := time.Duration(r.IntN(1<<22)) * time.Microsecond * 100
			if r.IntN(50) == 0 {
				d = time.Duration(r.Int64N(maxDelta+1)) * time.Millisecond
			}
			in = append(in, piezotone.Note{MIDI: r.IntN(140) - 6, Duration: d})
		}
		var got bytes.Buffer
		if err := Write(&got, in); err != nil {
			t.Fatal(err)
		}
		if want := gomidiWrite(t, in); !bytes.Equal(got.Bytes(), want) {
			t.Fatalf("trial %d: %v\ngot  % x\nwant % x", trial, in, got.Bytes(), want)
		}
	}
}

func TestWriteRefusesOnlyADeltaPastTheSMFLimit(t *testing.T) {
	const maxDelta = 0x0FFFFFFF * time.Millisecond
	ms := time.Millisecond
	for _, c := range []struct {
		name    string
		notes   []piezotone.Note
		wantErr string
	}{
		{"note one ms past the 4-byte VLQ", []piezotone.Note{{MIDI: 60, Duration: maxDelta + ms}}, "midi: note 0:"},
		{"note past 2^32 ms", []piezotone.Note{{MIDI: 60, Duration: (1<<32 + 5) * ms}}, "midi: note 0:"},
		{"rests that add up past the limit", []piezotone.Note{{MIDI: piezotone.Rest, Duration: maxDelta}, {MIDI: piezotone.Rest, Duration: ms}, {MIDI: 60, Duration: ms}}, "midi: note 1:"},
		{"last rest past the limit", []piezotone.Note{{MIDI: 60, Duration: ms}, {MIDI: piezotone.Rest, Duration: maxDelta + ms}}, "midi: note 1:"},
		{"negative duration", []piezotone.Note{{MIDI: 60, Duration: -ms}}, "midi: note 0:"},
		{"a rest and a note of exactly the limit", []piezotone.Note{{MIDI: piezotone.Rest, Duration: maxDelta}, {MIDI: 60, Duration: maxDelta}}, "<nil>"},
		{"a note shorter than the rest before it", []piezotone.Note{{MIDI: piezotone.Rest, Duration: 500 * ms}, {MIDI: 60, Start: 500 * ms, Duration: 10 * ms}}, "<nil>"},
		{"a note shorter than 1 ms is a valid delta of 0 ms", []piezotone.Note{{MIDI: 60, Duration: 500 * time.Microsecond}}, "<nil>"},
	} {
		var b bytes.Buffer
		err := Write(&b, c.notes)
		wroteBytes, wantBytes := b.Len() > 0, err == nil
		if !strings.HasPrefix(fmt.Sprint(err), c.wantErr) || wroteBytes != wantBytes {
			t.Errorf("%s: wrote %d bytes, error %v; want the error %s, and bytes only when there is no error", c.name, b.Len(), err, c.wantErr)
		}
	}
}

package midi

import (
	"bytes"
	"io"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	gm "gitlab.com/gomidi/midi/v2"
	"gitlab.com/gomidi/midi/v2/smf"

	"github.com/cr2007/piezotone"
)

func TestWriteKeepsMIDI0And127(t *testing.T) {
	in := []piezotone.Note{{MIDI: 0, Duration: 100 * time.Millisecond}, {MIDI: 127, Start: 100 * time.Millisecond, Duration: 100 * time.Millisecond}}
	var b bytes.Buffer
	if err := Write(&b, in); err != nil {
		t.Fatal(err)
	}
	if got, err := piezotone.FromMIDI(&b, piezotone.MIDIOptions{Track: -1, Channel: -1}); err != nil || !slices.Equal(got, in) {
		t.Errorf("read back %v, %v; want %v", got, err, in)
	}
}

func TestWriteRoundTrip(t *testing.T) {
	ms := time.Millisecond
	in := []piezotone.Note{
		{MIDI: 69, Duration: 250 * ms},
		{MIDI: piezotone.Rest, Start: 250 * ms, Duration: 100 * ms},
		{MIDI: 72, Start: 350 * ms, Duration: 400 * ms},
		{MIDI: 72, Start: 750 * ms, Duration: 5 * ms},
	}
	var b bytes.Buffer
	if err := Write(&b, in); err != nil {
		t.Fatal(err)
	}
	got, err := piezotone.FromMIDI(&b, piezotone.MIDIOptions{Track: -1, Channel: -1})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, in) {
		t.Errorf("read back %v, want %v: a repeated note must stay two notes", got, in)
	}
}

// gomidiWrite writes notes with gomidi by the rules of [Write]. It is the
// reference for Write.
func gomidiWrite(w io.Writer, notes []piezotone.Note) error {
	var tr smf.Track
	tr.Add(0, smf.MetaTempo(60))
	var restTicks uint32
	for _, n := range notes {
		ms := uint32(n.Duration.Milliseconds())
		if n.MIDI == piezotone.Rest || n.MIDI < 0 || n.MIDI > 127 {
			restTicks += ms
			continue
		}
		tr.Add(restTicks, gm.NoteOn(0, uint8(n.MIDI), 100))
		tr.Add(ms, gm.NoteOff(0, uint8(n.MIDI)))
		restTicks = 0
	}
	tr.Close(restTicks)
	s := smf.New()
	s.TimeFormat = smf.MetricTicks(1000)
	if err := s.Add(tr); err != nil {
		return err
	}
	_, err := s.WriteTo(w)
	return err
}

func TestWriteGivesTheBytesOfGomidi(t *testing.T) {
	r := rand.New(rand.NewPCG(15, 16))
	for trial := range 2000 {
		var in []piezotone.Note
		for range r.IntN(20) {
			d := time.Duration(r.IntN(1<<22)) * time.Microsecond * 100
			if r.IntN(50) == 0 {
				d = time.Duration(r.Int64N(1<<33)) * time.Millisecond
			}
			in = append(in, piezotone.Note{MIDI: r.IntN(140) - 6, Duration: d})
		}
		var got, want bytes.Buffer
		if err := Write(&got, in); err != nil {
			t.Fatal(err)
		}
		if err := gomidiWrite(&want, in); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Bytes(), want.Bytes()) {
			t.Fatalf("trial %d: %v\ngot  % x\nwant % x", trial, in, got.Bytes(), want.Bytes())
		}
	}
}

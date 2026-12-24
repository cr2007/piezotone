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
				d = time.Duration(r.Int64N(maxDelta+1)) * time.Millisecond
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

func TestWriteRefusesADeltaPastTheSMFLimit(t *testing.T) {
	const maxDelta = 0x0FFFFFFF * time.Millisecond
	ms := time.Millisecond
	tests := []struct {
		name  string
		notes []piezotone.Note
	}{
		{"note one ms past the 4-byte VLQ", []piezotone.Note{{MIDI: 60, Duration: maxDelta + ms}}},
		{"note past 2^32 ms", []piezotone.Note{{MIDI: 60, Duration: (1<<32 + 5) * ms}}},
		{"rests that add up past the limit", []piezotone.Note{{MIDI: piezotone.Rest, Duration: maxDelta}, {MIDI: piezotone.Rest, Duration: ms}, {MIDI: 60, Duration: ms}}},
		{"last rest past the limit", []piezotone.Note{{MIDI: 60, Duration: ms}, {MIDI: piezotone.Rest, Duration: maxDelta + ms}}},
		{"negative duration", []piezotone.Note{{MIDI: 60, Duration: -ms}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			if err := Write(&b, tc.notes); err == nil || b.Len() != 0 {
				t.Errorf("wrote %d bytes, error %v; want no bytes and an error", b.Len(), err)
			}
		})
	}
	var b bytes.Buffer
	if err := Write(&b, []piezotone.Note{{MIDI: piezotone.Rest, Duration: maxDelta}, {MIDI: 60, Duration: maxDelta}}); err != nil {
		t.Errorf("a rest and a note of exactly the limit gave %v", err)
	}
}

func TestWriteKeepsANoteShorterThanTheRestBeforeIt(t *testing.T) {
	ms := time.Millisecond
	in := []piezotone.Note{{MIDI: piezotone.Rest, Duration: 500 * ms}, {MIDI: 60, Start: 500 * ms, Duration: 10 * ms}}
	var b bytes.Buffer
	if err := Write(&b, in); err != nil {
		t.Fatal(err)
	}
}

func TestWriteTakesANoteShorterThan1ms(t *testing.T) {
	if err := Write(new(bytes.Buffer), []piezotone.Note{{MIDI: 60, Duration: 500 * time.Microsecond}}); err != nil {
		t.Errorf("Write of a 0.5 ms note: %v; want no error: 0 ms is a valid delta time", err)
	}
}

package midi

import (
	"bytes"
	"slices"
	"testing"
	"time"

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

// Package midi writes notes as a monophonic standard MIDI file (SMF type 0).
package midi

import (
	"io"

	gm "gitlab.com/gomidi/midi/v2"
	"gitlab.com/gomidi/midi/v2/smf"

	"github.com/cr2007/piezotone"
)

// Write writes notes on channel 0 at velocity 100. The file has 1000 ticks
// per quarter note at 60 BPM, so one tick is one millisecond.
func Write(w io.Writer, notes []piezotone.Note) error {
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

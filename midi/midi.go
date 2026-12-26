// Package midi writes notes as a monophonic standard MIDI file (SMF type 0).
package midi

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/cr2007/piezotone"
)

// maxDelta is the largest delta time that SMF allows: a VLQ of 4 bytes.
const maxDelta = 0x0FFFFFFF

// Write writes notes on channel 0 at velocity 100. A [piezotone.Rest] or
// a key outside 0 to 127 is silence. The file has 1000 ticks per quarter
// note at 60 BPM, so one tick is one millisecond. Source: Standard MIDI
// Files 1.0 (MIDI Manufacturers Association, 1996). Write returns an error
// and writes nothing when a duration is negative, or when a note or a run of
// silence is longer than 0x0FFFFFFF ms (about 74.5 h), the SMF delta limit.
// The error gives the index of the note.
func Write(w io.Writer, notes []piezotone.Note) error {
	// Step 1: Write the events and check each delta time.
	const tempo60BPM = "\x00\xff\x51\x03\x0f\x42\x40"
	trk := []byte(tempo60BPM)
	var restTicks int64
	for i, n := range notes {
		ms := n.Duration.Milliseconds()
		silent := n.MIDI == piezotone.Rest || n.MIDI < 0 || n.MIDI > 127
		if silent {
			restTicks += ms
		}
		if ms < 0 || ms > maxDelta || restTicks > maxDelta {
			return fmt.Errorf("midi: note %d: its duration is negative, or the note or the silence up to it is longer than %d ms, the SMF limit", i, maxDelta)
		}
		if silent {
			continue
		}
		trk = append(appendVLQ(trk, uint32(restTicks)), 0x90, byte(n.MIDI), 100)
		trk = append(appendVLQ(trk, uint32(ms)), 0x80, byte(n.MIDI), 0)
		restTicks = 0
	}
	// Step 2: Write the header and the track.
	trk = append(appendVLQ(trk, uint32(restTicks)), 0xff, 0x2f, 0x00)
	const header = "MThd\x00\x00\x00\x06\x00\x00\x00\x01\x03\xe8MTrk"
	_, err := w.Write(append(binary.BigEndian.AppendUint32([]byte(header), uint32(len(trk))), trk...))
	return err
}

// appendVLQ appends v to b as a MIDI variable-length quantity.
func appendVLQ(b []byte, v uint32) []byte {
	var tmp [5]byte
	i := len(tmp) - 1
	tmp[i] = byte(v & 0x7f)
	for v >>= 7; v > 0; v >>= 7 {
		i--
		tmp[i] = byte(v&0x7f) | 0x80
	}
	return append(b, tmp[i:]...)
}

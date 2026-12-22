package piezotone

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"testing"

	"gitlab.com/gomidi/midi/v2"
	"gitlab.com/gomidi/midi/v2/smf"
)

// readWithGomidi reads b with gomidi after the repairs of checkTracks. It
// returns the notes and track names that readSMF must give, and the gomidi
// file for its tempo map.
func readWithGomidi(b []byte) (spans []span, names map[int]string, s *smf.SMF, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("bad file: %v", p)
		}
	}()
	// Step 1: Read the repaired file with gomidi.
	if s, err = smf.ReadFrom(bytes.NewReader(checkTracks(b))); err != nil {
		return nil, nil, nil, err
	}
	if _, ok := s.TimeFormat.(smf.MetricTicks); !ok {
		return nil, nil, nil, errors.New("SMPTE time")
	}
	// Step 2: Collect the notes and the name of each track.
	type noteKey struct{ ch, key uint8 }
	names = map[int]string{}
	for ti, tr := range s.Tracks {
		var abs int64
		open := map[noteKey]int{}
		for _, ev := range tr {
			if abs += int64(ev.Delta); abs > math.MaxUint32 {
				return nil, nil, nil, errors.New("too long")
			}
			var ch, key, vel uint8
			var name string
			switch {
			case ev.Message.GetMetaTrackName(&name):
				names[ti] = name
			case ev.Message.GetNoteStart(&ch, &key, &vel):
				if i, ok := open[noteKey{ch, key}]; ok {
					spans[i].offTick = abs
				}
				open[noteKey{ch, key}] = len(spans)
				spans = append(spans, span{ti, int(ch), int(key), abs, -1})
			case ev.Message.GetNoteEnd(&ch, &key):
				if i, ok := open[noteKey{ch, key}]; ok {
					spans[i].offTick = abs
					delete(open, noteKey{ch, key})
				}
			}
		}
		for _, unended := range open {
			spans[unended].offTick = abs
		}
	}
	return spans, names, s, nil
}

func FuzzReadSMF(f *testing.F) {
	// Step 1: Add the test file, cut copies and odd events as seeds.
	s := testSMF(&testing.T{})
	f.Add(s)
	f.Add(s[:len(s)/2])
	f.Add(s[:len(s)-1])
	var tr smf.Track
	tr.Add(0, smf.MetaTrackSequenceName("Lead"))
	tr.Add(0, smf.MetaTempo(90))
	tr.Add(0, midi.NoteOn(0, 72, 100))
	tr.Add(10, smf.Message{0xFF, 0x51, 0x01, 0x07})
	tr.Add(10, smf.MetaTempo(150))
	tr.Add(10, midi.NoteOn(0, 72, 0))
	tr.Add(0, midi.ProgramChange(0, 3))
	tr.Add(5, smf.Message{0xF0, 0x01, 0xF7})
	tr.Close(4)
	f.Add(encodeSMF(&testing.T{}, 0, tr, tr))
	f.Add([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk\x00\x00\x00\x0b\x00\x90\x3c\x64\x00\xff\x05\x01x\x60\x3c\x00"))
	f.Add([]byte("MThd\x00\x00\x00\x06\x00\x01\x00\x02\x00\x60XXXX\x00\x00\x00\x01\x00MTrk\x00\x00\x00\x04\x00\x90\x3c\x64MTrk\x00\x00\x00\x03\x60\x3c\x00MTrk\x01"))
	// Step 2: Compare the errors, notes, names and times of both readers.
	f.Fuzz(func(t *testing.T, b []byte) {
		spans, names, old, oldErr := readWithGomidi(b)
		s, err := readSMF(b)
		if err == nil && s.longTrack >= 0 {
			err = errors.New("too long")
		}
		if (err == nil) != (oldErr == nil) {
			t.Fatalf("readSMF error %v, gomidi error %v", err, oldErr)
		}
		if err != nil {
			return
		}
		if !reflect.DeepEqual(s.spans, spans) || !maps.Equal(s.names, names) {
			t.Fatalf("readSMF %v %v, gomidi %v %v", s.spans, s.names, spans, names)
		}
		for _, sp := range spans {
			for _, tick := range []int64{sp.onTick, sp.offTick} {
				if got, want := s.timeAt(tick), old.TimeAt(tick); got != want {
					t.Fatalf("time at tick %d: %d us, gomidi %d us", tick, got, want)
				}
			}
		}
	})
}

// checkTracks returns b with the repairs of readSMF made in the bytes, so
// that gomidi reads it as readSMF does. Running status after a meta or
// sysex event gets the last status byte of its track. A track that the
// file cuts gets the length that is left. An event that claims more bytes
// than the file has ends the file.
func checkTracks(b []byte) []byte {
	if len(b) < 14 || string(b[:4]) != "MThd" || binary.BigEndian.Uint32(b[4:]) != 6 {
		return b
	}
	out := slices.Clone(b[:14])
	pos := 14
	var gomidiStatus byte
	for pos+8 <= len(b) {
		head, n := b[pos:pos+8], int(binary.BigEndian.Uint32(b[pos+4:]))
		pos += 8
		if string(head[:4]) != "MTrk" {
			end := min(pos+n, len(b))
			out, pos = append(append(out, head...), b[pos:end]...), end
			continue
		}
		trk, next, cut := walkTrack(b, pos, pos+n, &gomidiStatus)
		if cut {
			return append(binary.BigEndian.AppendUint32(append(out, "MTrk"...), uint32(len(trk))), trk...)
		}
		out = binary.BigEndian.AppendUint32(append(out, "MTrk"...), uint32(min(n, len(b)-pos)+len(trk)-(next-pos)))
		out, pos = append(out, trk...), next
	}
	return append(out, b[pos:]...)
}

// walkTrack copies the events of the track chunk from pos to end. It
// returns them with the repaired status bytes, the position after them,
// and cut when an event claims more bytes than the file has. status is
// the running status, which goes on across tracks.
func walkTrack(b []byte, pos, end int, status *byte) (trk []byte, next int, cut bool) {
	vlq := func() (v uint32, ok bool) {
		for pos < len(b) {
			c := b[pos]
			pos++
			if v = v<<7 | uint32(c&0x7F); c < 0x80 {
				return v, true
			}
		}
		return 0, false
	}
	dataBytes := func(s byte) int {
		programChange, channelPressure := s>>4 == 0xC, s>>4 == 0xD
		if programChange || channelPressure {
			return 1
		}
		return 2
	}
	// Step 1: Copy the events up to the end of the chunk.
	var trackStatus byte
	for pos < end {
		j := pos
		if _, deltaOK := vlq(); !deltaOK || pos == len(b) {
			break
		}
		// Step 1.1: Skip the event; add a lost track status byte.
		c := b[pos]
		pos++
		switch {
		case c == 0xFF || c == 0xF0 || c == 0xF7:
			*status = 0
			if isMeta := c == 0xFF; isMeta {
				pos++
			}
			n, ok := vlq()
			if !ok {
				break
			}
			if int64(n) > int64(len(b)-pos) {
				return trk, len(b), true
			}
			pos += int(n)
		case c >= 0x80 && c <= 0xEF:
			*status, trackStatus = c, c
			pos += dataBytes(c)
		case *status != 0:
			pos += dataBytes(*status) - 1
		case trackStatus != 0:
			trk = append(append(trk, b[j:pos-1]...), trackStatus)
			j, *status = pos-1, trackStatus
			pos += dataBytes(trackStatus) - 1
		default:
			pos++
		}
		trk = append(trk, b[j:min(pos, len(b))]...)
	}
	return trk, min(pos, len(b)), false
}

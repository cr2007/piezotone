package piezotone

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"gitlab.com/gomidi/midi/v2"
	"gitlab.com/gomidi/midi/v2/smf"
)

func TestFromMIDIReaderEdgeCases(t *testing.T) {
	// Step 1: Build the input files.
	const (
		c4For96Ticks = "\x00\x90\x3c\x64\x60\x80\x3c\x00"
		endOfTrack   = "\x00\xff\x2f\x00"
		longestDelta = 0x0FFFFFFF
	)
	anyPart := MIDIOptions{Track: -1, Channel: -1}
	oneTrack := func(trk string) []byte {
		return append(binary.BigEndian.AppendUint32([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk"), uint32(len(trk))), trk...)
	}
	full := testSMF(t)
	const fullNotes = "79:250 72:250 74:250 R:250 76:500 76:250"
	withByte := func(at int, b byte) []byte {
		c := bytes.Clone(full)
		c[at] = b
		return c
	}
	c4ThenText := func(noteTicks uint32, textDeltas ...uint32) []byte {
		var tr smf.Track
		tr.Add(0, midi.NoteOn(0, 60, 100))
		tr.Add(noteTicks, midi.NoteOff(0, 60))
		for _, d := range textDeltas {
			tr.Add(d, smf.MetaText("x"))
		}
		tr.Close(0)
		return encodeSMF(t, 96, tr, tr)
	}
	var past2To32, upTo2To32Minus1 []uint32
	for range 17 {
		past2To32 = append(past2To32, longestDelta)
	}
	upTo2To32Minus1 = append(past2To32[:15:15], 1<<32-1-96-15*longestDelta)
	var tempoNearNoteOff smf.Track
	tempoNearNoteOff.Add(0, midi.NoteOn(0, 60, 100))
	tempoNearNoteOff.Add(479, smf.MetaTempo(60))
	tempoNearNoteOff.Add(1, midi.NoteOff(0, 60))
	tempoNearNoteOff.Add(1, smf.MetaTempo(30))
	tempoNearNoteOff.Close(0)
	twoChannels := oneTrack("\x00\x90\x3c\x64\x60\x80\x3c\x00" + "\x00\x91\x48\x64\x60\x81\x48\x00" + "\x00\x91\x4a\x64\x60\x81\x4a\x00" + endOfTrack)

	// Step 2: Check the notes or the error of each file.
	for _, tc := range []struct {
		name string
		file []byte
		o    MIDIOptions
		want string
	}{
		{"a track longer than 2^32 ticks is an error that names the first such track, also track 0 after its last note", c4ThenText(96, past2To32...), anyPart, "error: MIDI track 0 is longer"},
		{"a track of 2^32-1 ticks plays", c4ThenText(96, upTo2To32Minus1...), anyPart, "60:500"},
		{"a note that ends at 24 h plays", c4ThenText(96 * 2 * 3600 * 24), anyPart, "60:86400000"},
		{"a note that ends 1 tick after 24 h is an error", c4ThenText(96*2*3600*24 + 1), anyPart, "error: 24 h"},
		{"channel 0 with any track takes the notes of channel 0, not the pick", twoChannels, MIDIOptions{Track: -1, Channel: 0}, "60:500"},
		{"the pick counts the notes of each channel of a track apart", twoChannels, anyPart, "72:500 74:500"},
		{"track 0 takes the notes of track 0 only", full, MIDIOptions{Track: 0, Channel: -1}, "error: no notes in MIDI track 0"},
		{"a file with no notes names no track in the error", oneTrack(endOfTrack), anyPart, "error: track -1, channel -1"},
		{"a note that ends at its start tick is dropped, also at tick 0", oneTrack("\x00\x90\x3c\x64\x00\x80\x3c\x00\x60\x90\x3e\x64\x60\x80\x3e\x00" + endOfTrack), anyPart, "62:500"},
		{"a tempo event changes the time from its own tick on, not before", encodeSMF(t, 480, tempoNearNoteOff), anyPart, "60:501"},
		{"a tempo event with 128 data bytes is read as gomidi reads it", oneTrack("\x00\xff\x51\x81\x00\xff\xff" + strings.Repeat("\x00", 126) + c4For96Ticks + endOfTrack), anyPart, "60:66"},
		{"a file starts with MThd", withByte(0, 'X'), anyPart, "error: no MThd chunk"},
		{"a file of format 2 plays", withByte(9, 2), anyPart, fullNotes},
		{"tracks past the count in the header are ignored", withByte(11, 2), MIDIOptions{Track: 2, Channel: -1}, "error: no notes in MIDI track 2"},
		{"a 0x80 byte inside a delta time continues it", oneTrack("\x00\x90\x3c\x64\x81\x80\x00\x80\x3c\x00" + endOfTrack), anyPart, "60:85333"},
		{"status byte 0xEF is a pitch bend on channel 16, not a data byte", oneTrack("\x00\x90\x3c\x64\x00\xef\x00\x40\x60\x80\x3c\x00" + endOfTrack), anyPart, "60:500"},
		{"a file that ends after a delta time keeps the notes before it", oneTrack(c4For96Ticks + "\x00"), anyPart, "60:500"},
		{"a track that fills the file and ends inside a delta time keeps the notes before it", oneTrack(c4For96Ticks + "\x81"), anyPart, "60:500"},
		{"a file that ends after the length of a track chunk keeps the notes before it", append(bytes.Clone(full), "MTrk\x00\x00\x00\x04"...), anyPart, fullNotes},
		{"a chunk that claims more bytes than the file has ends the file", append(bytes.Clone(full), "XXXX\x00\x00\x00\x10ab"...), anyPart, fullNotes},
		{"a note with no note off ends at the end-of-track event, also in the last bytes of the file", oneTrack("\x00\x90\x3c\x64\x60\xff\x2f\x00"), anyPart, "60:500"},
		{"an event that claims more bytes than the file has is dropped with its delta time", oneTrack(c4For96Ticks + "\x00\x90\x3e\x64\x60\xff\x01\x05x"), anyPart, "60:500"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notes, err := FromMIDI(bytes.NewReader(tc.file), tc.o)
			if wantErr, ok := strings.CutPrefix(tc.want, "error: "); ok {
				if err == nil || !strings.Contains(err.Error(), wantErr) {
					t.Errorf("FromMIDI = %s, %v; want an error with %q", short(notes), err, wantErr)
				}
				return
			}
			if got := short(notes); err != nil || got != tc.want {
				t.Errorf("FromMIDI = %s, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestFromMIDIPartWithTwoVoicesHalfTheTimeIsNotASingleLine(t *testing.T) {
	var twoVoices smf.Track
	twoVoices.Add(0, midi.NoteOn(1, 60, 100))
	for i := range 60 {
		twoVoices.Add(0, midi.NoteOn(1, uint8(64+i%5), 100))
		twoVoices.Add(100, midi.NoteOff(1, uint8(64+i%5)))
		if i == 29 {
			twoVoices.Add(0, midi.NoteOff(1, 60))
		}
	}
	twoVoices.Close(0)
	tune := partTrack("", 0, 40, 72, false)
	notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 480, twoVoices, tune)), MIDIOptions{Track: -1, Channel: -1})
	if err != nil || len(notes) == 0 || notes[0].MIDI != 72 {
		t.Errorf("FromMIDI = %s, %v; want the tune (72 first): 61 notes with one voice for half the time are not a single line", short(notes[:min(3, len(notes))]), err)
	}
}

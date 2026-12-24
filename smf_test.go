package piezotone

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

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
	f.Add(oneTrackSMF("\x00\x90\x3c\x64\x00\xff\x05\x01x\x60\x3c\x00"))
	f.Add(oneTrackSMF("\x00\x90\x48\x64\x0a\xff\x51\x00\x0a\x80\x48\x00"))
	f.Add([]byte("MThd\x00\x00\x00\x06\x00\x01\x00\x02\x00\x60XXXX\x00\x00\x00\x01\x00MTrk\x00\x00\x00\x04\x00\x90\x3c\x64MTrk\x00\x00\x00\x03\x60\x3c\x00MTrk\x01"))
	// Step 2: Compare the errors, notes, names and times of both readers.
	f.Fuzz(compareReaders)
}

// compareReaders fails t when readSMF and gomidi on checkTracks(b) give a
// different error, different notes, track names or note times. On a
// platform other than amd64, it skips a time after a tempo so slow that
// a segment can reach 2^63 ns: there gomidi gives the platform result.
func compareReaders(t *testing.T, b []byte) {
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
	slowTempo := slices.ContainsFunc(s.tempos, func(tp tempo) bool { return 6e10*math.MaxUint32/(tp.bpm*float64(s.tpq)) >= 1<<63 })
	for _, sp := range spans {
		for _, tick := range []int64{sp.onTick, sp.offTick} {
			got, want := s.timeAt(tick), old.TimeAt(tick)
			if gomidiGivesThePlatformResult := slowTempo && runtime.GOARCH != "amd64"; got != want && gomidiGivesThePlatformResult {
				t.Skipf("time at tick %d: %d us, gomidi %d us; for a tempo segment of 2^63 ns or more, readSMF gives the amd64 result and gomidi the %s result", tick, got, want, runtime.GOARCH)
			}
			if got != want {
				t.Fatalf("time at tick %d: %d us, gomidi %d us", tick, got, want)
			}
		}
	}
}

func TestReadSMFAgreesWithGomidiAtEveryChunkLengthAndCut(t *testing.T) {
	const (
		header = "MThd\x00\x00\x00\x06\x00\x01\x00\x02\x01\xe0"
		lead   = "\x00\x90\x48\x64\x00\xff\x03\x02hi\x83\x60\x48\x00\x00\xf0\x02\x7e\xf7\x00\x90\x4a\x64\x80\x80\x80\x83\x60\x80\x4a\x00\x00\xff\x2f\x00"
		bass   = "\x00\x91\x30\x64\x60\x81\x30\x00"
	)
	for leadLen := range len(lead) + 3 {
		for bassLen := range len(bass) + 3 {
			b := binary.BigEndian.AppendUint32([]byte(header+"MTrk"), uint32(leadLen))
			b = binary.BigEndian.AppendUint32(append(b, lead+"MTrk"...), uint32(bassLen))
			b = append(b, bass...)
			for cut := 14; cut <= len(b); cut++ {
				name := fmt.Sprintf("lead%d/bass%d/cut%d", leadLen, bassLen, cut)
				if !t.Run(name, func(t *testing.T) { compareReaders(t, b[:cut]) }) {
					return
				}
			}
		}
	}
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
		head := b[pos : pos+8]
		n := int(min(int64(binary.BigEndian.Uint32(head[4:])), math.MaxInt-int64(len(b))))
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
// and cut when the track ends the file: an event claims more bytes than
// the file has, or the file ends inside or right after a delta time,
// which is then dropped. status is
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
			return trk, len(b), true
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

func TestFromMIDIReaderEdgeCases(t *testing.T) {
	// Step 1: Build the input files.
	const (
		c4For96Ticks = "\x00\x90\x3c\x64\x60\x80\x3c\x00"
		endOfTrack   = "\x00\xff\x2f\x00"
		longestDelta = 0x0FFFFFFF
	)
	anyPart := MIDIOptions{Track: -1, Channel: -1}
	full := testSMF(t)
	const fullNotes = "79:250 72:250 74:250 R:250 76:500 76:250"
	withByte := func(at int, b byte) []byte {
		c := bytes.Clone(full)
		c[at] = b
		return c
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

	// Step 2: Check the notes or the error of each file.
	for _, tc := range []struct {
		name string
		file []byte
		o    MIDIOptions
		want string
	}{
		{"a track longer than 2^32 ticks is an error that names the first such track, also track 0 after its last note", c4ThenText(t, 96, past2To32...), anyPart, "error: MIDI track 0 is longer"},
		{"a track of 2^32-1 ticks plays", c4ThenText(t, 96, upTo2To32Minus1...), anyPart, "60:500"},
		{"a tempo event changes the time from its own tick on, not before", encodeSMF(t, 480, tempoNearNoteOff), anyPart, "60:501"},
		{"a tempo event with 128 data bytes is read as gomidi reads it", oneTrackSMF("\x00\xff\x51\x81\x00\xff\xff" + strings.Repeat("\x00", 126) + c4For96Ticks + endOfTrack), anyPart, "60:66"},
		{"a file starts with MThd", withByte(0, 'X'), anyPart, "error: no MThd chunk"},
		{"a file of format 2 plays", withByte(9, 2), anyPart, fullNotes},
		{"tracks past the count in the header are ignored", withByte(11, 2), MIDIOptions{Track: 2, Channel: -1}, "error: no notes in MIDI track 2"},
		{"a 0x80 byte inside a delta time continues it", oneTrackSMF("\x00\x90\x3c\x64\x81\x80\x00\x80\x3c\x00" + endOfTrack), anyPart, "60:85333"},
		{"status byte 0xEF is a pitch bend on channel 16, not a data byte", oneTrackSMF("\x00\x90\x3c\x64\x00\xef\x00\x40\x60\x80\x3c\x00" + endOfTrack), anyPart, "60:500"},
		{"a file that ends after a delta time keeps the notes before it", oneTrackSMF(c4For96Ticks + "\x00"), anyPart, "60:500"},
		{"a track that fills the file and ends inside a delta time keeps the notes before it", oneTrackSMF(c4For96Ticks + "\x81"), anyPart, "60:500"},
		{"a file that ends after the length of a track chunk keeps the notes before it", append(bytes.Clone(full), "MTrk\x00\x00\x00\x04"...), anyPart, fullNotes},
		{"a chunk that claims more bytes than the file has ends the file", append(bytes.Clone(full), "XXXX\x00\x00\x00\x10ab"...), anyPart, fullNotes},
		{"a note with no note off ends at the end-of-track event, also in the last bytes of the file", oneTrackSMF("\x00\x90\x3c\x64\x60\xff\x2f\x00"), anyPart, "60:500"},
		{"an event that claims more bytes than the file has is dropped with its delta time", oneTrackSMF(c4For96Ticks + "\x00\x90\x3e\x64\x60\xff\x01\x05x"), anyPart, "60:500"},
	} {
		t.Run(tc.name, func(t *testing.T) { checkNotes(t, tc.file, tc.o, tc.want) })
	}
}

func TestFromMIDIBadHeaderIsAnError(t *testing.T) {
	for name, h := range map[string]string{
		"SMPTE time and no tracks": "MThd\x00\x00\x00\x06\x00\x0000\xe00",
		"cut division":             "MThd\x00\x00\x00\x06\x00\x0100\x81",
		"only the chunk type":      "MThd",
	} {
		if _, err := FromMIDI(strings.NewReader(h), MIDIOptions{Track: -1, Channel: -1}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestFromMIDITrackPast2To32TicksIsAnError(t *testing.T) {
	const longestSMFDelta = 0x0FFFFFFF
	var tr smf.Track
	tr.Add(0, midi.NoteOn(0, 72, 100))
	tr.Add(10, midi.NoteOff(0, 72))
	for range 17 {
		tr.Add(longestSMFDelta, smf.MetaText("x"))
	}
	tr.Add(0, midi.NoteOn(0, 74, 100))
	tr.Add(10, midi.NoteOff(0, 74))
	tr.Close(0)
	notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 960, tr)), MIDIOptions{Track: -1, Channel: -1})
	if err == nil {
		t.Errorf("FromMIDI = %s, no error", short(notes))
	}
}

func TestFromMIDITrackPast2To32TicksOnlyAtItsEndIsAnError(t *testing.T) {
	const longestSMFDelta = 0x0FFFFFFF
	var tr smf.Track
	tr.Add(0, midi.NoteOn(0, 72, 100))
	tr.Add(10, midi.NoteOff(0, 72))
	for range 16 {
		tr.Add(longestSMFDelta, smf.MetaText("x"))
	}
	tr.Close(100)
	if notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 960, tr)), MIDIOptions{Track: -1, Channel: -1}); err == nil {
		t.Errorf("FromMIDI = %s, no error; want an error: the end-of-track event is past 2^32 ticks", short(notes))
	}
}

func TestFromMIDITrackPast2To32TicksWithNoEndEventIsAnError(t *testing.T) {
	const longestSMFDelta = 0x0FFFFFFF
	var tr smf.Track
	tr.Add(0, midi.NoteOn(0, 72, 100))
	tr.Add(10, midi.NoteOff(0, 72))
	for range 17 {
		tr.Add(longestSMFDelta, smf.MetaText("x"))
	}
	tr.Close(0)
	const endOfTrack = "\x00\xff\x2f\x00"
	b, found := bytes.CutSuffix(encodeSMF(t, 960, tr), []byte(endOfTrack))
	if notes, err := FromMIDI(bytes.NewReader(b), MIDIOptions{Track: -1, Channel: -1}); !found || err == nil {
		t.Errorf("FromMIDI = %s, no error (end event cut: %v); want an error: an event is past 2^32 ticks", short(notes), found)
	}
}

func TestFromMIDITempoWithNoDataIsAnError(t *testing.T) {
	var tr smf.Track
	tr.Add(0, midi.NoteOn(0, 72, 100))
	tr.Add(10, smf.Message{0xFF, 0x51, 0x00})
	tr.Add(10, midi.NoteOff(0, 72))
	tr.Add(0, midi.NoteOn(0, 74, 100))
	tr.Add(10, midi.NoteOff(0, 74))
	tr.Close(0)
	if notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 960, tr)), MIDIOptions{Track: -1, Channel: -1}); err == nil {
		t.Errorf("FromMIDI = %s, no error", short(notes))
	}
}

func TestFromMIDIRunningStatusGoesOnAfterMeta(t *testing.T) {
	const (
		c4On, c4OffByRunningStatus = "\x00\x90\x3c\x64", "\x60\x3c\x00"
		d4On, d4OffByRunningStatus = "\x00\x90\x3e\x64", "\x60\x3e\x00"
		lyricX, lyricY             = "\x00\xff\x05\x01x", "\x00\xff\x05\x01y"
		e4After384Ticks            = "\x83\x00\x90\x40\x64\x60\x40\x00"
		endOfTrack                 = "\x00\xff\x2f\x00"
	)
	trk := c4On + lyricX + c4OffByRunningStatus + d4On + lyricY + d4OffByRunningStatus + e4After384Ticks + endOfTrack
	notes, err := FromMIDI(bytes.NewReader(oneTrackSMF(trk)), MIDIOptions{Track: -1, Channel: -1})
	if got := short(notes); err != nil || got != "60:500 62:500 R:2000 64:500" {
		t.Errorf("FromMIDI = %s, %v", got, err)
	}
}

func TestFromMIDIHugeEventEndsTheFileWithoutAllocating(t *testing.T) {
	const c4For96Ticks = "\x00\x90\x3c\x64\x60\x3c\x00"
	for name, bad := range map[string]string{
		"text event of 2^28-1 bytes":                       "\x00\xff\x01\xff\xff\xff\x7f",
		"sysex of 2^28-1 bytes":                            "\x00\xf0\xff\xff\xff\x7f",
		"2^28 bytes in a 5-byte length":                    "\x00\xff\x01\x81\x80\x80\x80\x00",
		"long text after a data byte after a lyric":        "\x00\xff\x05\x01x\x00\x3c\x00\x00\xff\x01\xff\xff\x7f",
		"long text after status F4, not allowed in a file": "\x00\xf4\x00\x00\xff\x01\xff\xff\x7f",
	} {
		trk := c4For96Ticks + bad
		b := oneTrackSMF(trk)
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		notes, err := FromMIDI(bytes.NewReader(b), MIDIOptions{Track: -1, Channel: -1})
		runtime.ReadMemStats(&m1)
		if mb := (m1.TotalAlloc - m0.TotalAlloc) >> 20; mb > 1 || short(notes) != "60:500" {
			t.Errorf("%s: FromMIDI = %s, %v; %d MB allocated", name, short(notes), err, mb)
		}
	}
}

func TestFromMIDIFileEndsInsideLastTrackKeepsTheNotes(t *testing.T) {
	full := testSMF(t)
	want, _ := FromMIDI(bytes.NewReader(full), MIDIOptions{Track: -1, Channel: -1})
	got, err := FromMIDI(bytes.NewReader(full[:len(full)-4]), MIDIOptions{Track: -1, Channel: -1})
	if err != nil || short(got) != short(want) {
		t.Errorf("FromMIDI = %s, %v; want %s", short(got), err, short(want))
	}
}

func TestFromMIDIDeltaCutPastItsChunkKeepsTheNotes(t *testing.T) {
	const note72For480Ticks, deltaGoesOn = "\x00\x90\x48\x64\x83\x60\x80\x48\x00", "\x81"
	b := []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xe0MTrk")
	b = binary.BigEndian.AppendUint32(b, uint32(len(note72For480Ticks+deltaGoesOn)))
	b = append(b, note72For480Ticks+deltaGoesOn+deltaGoesOn...)
	notes, err := FromMIDI(bytes.NewReader(b), MIDIOptions{Track: -1, Channel: -1})
	if got := short(notes); err != nil || got != "72:500" {
		t.Errorf("FromMIDI = %s, %v; want the note before the cut delta time", got, err)
	}
}

func TestFromMIDIChunkLengthOf2To31OrMoreEndsAtTheFileEnd(t *testing.T) {
	const (
		header      = "MThd\x00\x00\x00\x06\x00\x01\x00\x02\x00\x60"
		c4Track     = "MTrk\x00\x00\x00\x08\x00\x90\x3c\x64\x60\x80\x3c\x00"
		d4AfterC4   = "\x60\x90\x3e\x64\x60\x80\x3e\x00"
		maxDuration = 10 * time.Second
	)
	for _, length := range []uint32{0x80000000, 0xFFFFFFF8, 0xFFFFFFFF} {
		for _, c := range []struct{ chunk, want string }{{"MTrk", "60:500 62:500"}, {"XFIL", "60:500"}} {
			file := binary.BigEndian.AppendUint32([]byte(header+c4Track+c.chunk), length)
			file = append(file, d4AfterC4...)
			t.Run(fmt.Sprintf("%s %#x", c.chunk, length), func(t *testing.T) {
				done := make(chan struct{})
				go func() {
					defer close(done)
					checkNotes(t, file, MIDIOptions{Track: -1, Channel: 0}, c.want)
				}()
				select {
				case <-done:
				case <-time.After(maxDuration):
					t.Fatalf("FromMIDI did not return in %v; a length of 2^31 or more must not wrap to a negative int", maxDuration)
				}
			})
		}
	}
}

func TestFromMIDITrackChunkCountDoesNotWrapAt65536(t *testing.T) {
	file := []byte("MThd\x00\x00\x00\x06\x00\x01\x00\x02\x00\x60")
	file = append(file, strings.Repeat("MTrk\x00\x00\x00\x00", 65537)...)
	file = append(file, "MTrk\x00\x00\x00\x08\x00\x90\x3c\x64\x60\x80\x3c\x00"...)
	checkNotes(t, file, MIDIOptions{Track: -1, Channel: -1}, "error: more than 32767 track chunks")
}

func TestFromMIDINoteWithNoNoteOffEndsWithItsTrack(t *testing.T) {
	var tr smf.Track
	tr.Add(0, midi.NoteOn(0, 72, 100))
	tr.Add(480, midi.NoteOn(0, 74, 100))
	tr.Add(480, midi.NoteOff(0, 74))
	tr.Add(480, smf.MetaText("end"))
	tr.Close(0)
	notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 480, tr)), MIDIOptions{Track: -1, Channel: -1})
	if got := short(notes); err != nil || got != "72:500 74:500 72:500" {
		t.Errorf("FromMIDI = %s, %v; want 72 to sound until the end of the track", got, err)
	}
}

func TestFromMIDIMetaEventsDoNotChangeTheNotes(t *testing.T) {
	const text, endOfTrack = "\x00\xff\x01\x00", "\x00\xff\x2f\x00"
	r := rand.New(rand.NewPCG(7, 8))
	for trial := range 200 {
		// Step 1: Build one track with text events and one without.
		var plain, withMeta strings.Builder
		status := byte(0)
		for range 2 + r.IntN(20) {
			ev := []byte{byte(r.IntN(100)), 0x90 | byte(r.IntN(2)), byte(48 + r.IntN(24)), byte(r.IntN(2) * 100)}
			if r.IntN(3) == 0 {
				ev[1] &^= 0x10
			}
			if r.IntN(2) == 0 {
				withMeta.WriteString(text)
			}
			if ev[1] == status {
				ev = append(ev[:1], ev[2:]...)
			} else {
				status = ev[1]
			}
			plain.Write(ev)
			withMeta.Write(ev)
		}
		// Step 2: Compare the notes and errors of the two files.
		want, wantErr := FromMIDI(bytes.NewReader(oneTrackSMF(plain.String()+endOfTrack)), MIDIOptions{Track: -1, Channel: -1})
		got, err := FromMIDI(bytes.NewReader(oneTrackSMF(withMeta.String()+endOfTrack)), MIDIOptions{Track: -1, Channel: -1})
		if short(got) != short(want) || fmt.Sprint(err) != fmt.Sprint(wantErr) {
			t.Fatalf("trial %d: text events change the notes from %s (%v) to %s (%v); running status must stay after a meta event", trial, short(want), wantErr, short(got), err)
		}
	}
}

func TestFromMIDITimesMatchTheTicks(t *testing.T) {
	const ppq, endOfTrack = 96, "\x00\xff\x2f\x00"
	r := rand.New(rand.NewPCG(13, 14))
	checked := 0
	vlq := func(v uint32) string {
		b := []byte{byte(v & 0x7f)}
		for v >>= 7; v > 0; v >>= 7 {
			b = append([]byte{byte(v&0x7f) | 0x80}, b...)
		}
		return string(b)
	}
	for trial := range 300 {
		// Step 1: Build random notes and gaps and their lengths at 120 BPM.
		var trk strings.Builder
		var want []string
		var ticks uint64
		for k := range 1 + r.IntN(6) {
			var gap uint64
			longestDelta, parts := uint32(0x0FFFFFFF), r.IntN(4)
			if pastTwoTo32Ticks := trial%3 == 0 && k == 1; pastTwoTo32Ticks {
				parts = 17
			}
			for range parts {
				part := uint32(r.IntN(2000))
				if parts == 17 {
					part = longestDelta
				}
				gap += uint64(part)
				trk.WriteString(vlq(part) + "\xff\x01\x00")
			}
			length := uint32(1 + r.IntN(4*ppq))
			trk.WriteString("\x00\x90" + string(rune(60+k)) + "\x64" + vlq(length) + "\x80" + string(rune(60+k)) + "\x00")
			ms := func(t uint64) int64 { return int64(math.Round(float64(t) * 500 / ppq)) }
			if gap > 0 && k > 0 {
				want = append(want, fmt.Sprintf("R:%d", ms(ticks+gap)-ms(ticks)))
			}
			ticks += gap
			want = append(want, fmt.Sprintf("%d:%d", 60+k, ms(ticks+uint64(length))-ms(ticks)))
			ticks += uint64(length)
		}
		// Step 2: Compare the notes of FromMIDI with the lengths.
		notes, err := FromMIDI(bytes.NewReader(oneTrackSMF(trk.String()+endOfTrack)), MIDIOptions{Track: -1, Channel: -1})
		if err == nil {
			checked++
		}
		if err == nil && short(notes) != strings.Join(want, " ") {
			t.Fatalf("trial %d: FromMIDI = %s, want %s at 120 BPM, or an error", trial, short(notes), strings.Join(want, " "))
		}
	}
	// Step 3: Check that enough files gave notes.
	if checked < 150 {
		t.Errorf("only %d of 300 files gave notes; the test needs more", checked)
	}
}

func TestFromMIDITimeSumsEachTempo(t *testing.T) {
	q := func(bpm int) int { return int(math.Round(6e7 / float64(bpm))) }
	tempo := func(bpm int) smf.Message {
		v := q(bpm)
		return smf.Message{0xFF, 0x51, 0x03, byte(v >> 16), byte(v >> 8), byte(v)}
	}
	var tr smf.Track
	tr.Add(0, tempo(121))
	tr.Add(0, midi.NoteOn(0, 60, 100))
	tr.Add(1, midi.NoteOff(0, 60))
	at, total := 1, q(121)
	for bpm := 122; bpm <= 180; bpm++ {
		tr.Add(uint32(480*(bpm-121)-at), tempo(bpm))
		at, total = 480*(bpm-121), total+q(bpm)
	}
	tr.Add(uint32(480*60-at), midi.NoteOn(0, 72, 100))
	tr.Add(480, midi.NoteOff(0, 72))
	tr.Close(0)
	notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 480, tr)), MIDIOptions{Track: -1, Channel: -1})
	ms := func(us int) int { return int(math.Round(float64(us) / 1000)) }
	want := fmt.Sprintf("60:1 R:%d 72:%d", ms(total)-1, ms(total+q(180))-ms(total))
	if got := short(notes); err != nil || got != want {
		t.Errorf("FromMIDI = %s, %v; want %s", got, err, want)
	}
}

func TestFromMIDILaterTempoAtTheSameTickWins(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 22))
	const ppq = 480
	for trial := range 200 {
		type change struct {
			tick int64
			bpm  float64
		}
		// Step 1: Build two tracks of random tempo events.
		var changes []change
		var tracks []smf.Track
		for range 2 {
			var tr smf.Track
			var tick int64
			for range 4 + r.IntN(12) {
				d := int64(r.IntN(2) * ppq)
				tick += d
				bpm := float64(40 + r.IntN(200))
				tr.Add(uint32(d), smf.MetaTempo(bpm))
				changes = append(changes, change{tick, bpm})
			}
			tr.Close(0)
			tracks = append(tracks, tr)
		}
		// Step 2: Find the note lengths; the later event wins at a tick.
		slices.SortStableFunc(changes, func(a, b change) int { return cmp.Compare(a.tick, b.tick) })
		var lead smf.Track
		var want []int
		msAt := func(tick int64) float64 {
			ms, at, bpm := 0.0, int64(0), 120.0
			for _, c := range changes {
				if c.tick >= tick {
					break
				}
				ms += float64(c.tick-at) * 60000 / (bpm * ppq)
				at, bpm = c.tick, c.bpm
			}
			return ms + float64(tick-at)*60000/(bpm*ppq)
		}
		for k := range 16 {
			lead.Add(0, midi.NoteOn(0, uint8(60+k), 100))
			lead.Add(ppq, midi.NoteOff(0, uint8(60+k)))
			want = append(want, int(math.Round(msAt(int64(k+1)*ppq))-math.Round(msAt(int64(k)*ppq))))
		}
		lead.Close(0)
		// Step 3: Compare the notes of FromMIDI with the lengths.
		notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, ppq, append(tracks, lead)...)), MIDIOptions{Track: 2, Channel: 0})
		sameWithin1ms := err == nil && len(notes) == len(want)
		for i := 0; sameWithin1ms && i < len(want); i++ {
			sameWithin1ms = abs(int(notes[i].Duration.Milliseconds())-want[i]) <= 1
		}
		if !sameWithin1ms {
			t.Fatalf("trial %d: FromMIDI = %s, %v; want lengths %v ms: at equal ticks, the tempo event that comes later in the file wins", trial, short(notes), err, want)
		}
	}
}

func TestFromMIDIReadsTrackChunk32767(t *testing.T) {
	file := []byte("MThd\x00\x00\x00\x06\x00\x01\xff\xff\x00\x60")
	file = append(file, strings.Repeat("MTrk\x00\x00\x00\x00", math.MaxInt16)...)
	file = append(file, "MTrk\x00\x00\x00\x08\x00\x90\x3c\x64\x60\x80\x3c\x00"...)
	checkNotes(t, file, MIDIOptions{Track: -1, Channel: -1}, "60:500")
}

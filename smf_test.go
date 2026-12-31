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
	s := testSMF()
	f.Add(s)
	f.Add(s[:len(s)/2])
	f.Add(s[:len(s)-1])
	const shortTempo, c5OffAndProgram, sysex = "\xff\x51\x01\x07", "\x90\x48\x00\x00\xc0\x03", "\xf0\x02\x01\xf7"
	lead := trackName("Lead") + tempoEvent(0, 90) + noteOn(0, 0, 72) + event(10, shortTempo) + tempoEvent(10, 150) +
		event(10, c5OffAndProgram) + event(5, sysex) + event(4, "\xff\x2f\x00")
	f.Add(smfFile(960, lead, lead))
	f.Add(smfFile(96, noteOn(0, 0, 60)+"\x00\xff\x05\x01x\x60\x3c\x00"))
	f.Add(smfFile(96, noteOn(0, 0, 72)+event(10, "\xff\x51\x00")+noteOff(10, 0, 72)))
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
	t.Parallel()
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
	// Step 1: Build the parts of the files.
	const (
		text         = "\xff\x01\x01x"
		longestDelta = 0x0FFFFFFF
		fullNotes    = "79:250 72:250 74:250 R:250 76:500 76:250"
	)
	longText := event(longestDelta, text)
	c4 := noteOn(0, 0, 60) + noteOff(96, 0, 60)
	c4Running := noteOn(0, 0, 60) + "\x60\x3c\x00"
	past2To32 := c4 + strings.Repeat(longText, 17)
	upTo2To32Minus1 := c4 + strings.Repeat(longText, 15) + event(1<<32-1-96-15*longestDelta, text) + endOfTrack
	full := testSMF()
	withByte := func(at int, b byte) []byte {
		c := bytes.Clone(full)
		c[at] = b
		return c
	}
	c4AfterEmptyTracks := func(n int) []byte { return smfFile(96, append(slices.Repeat([]string{""}, n), c4)...) }

	// Step 2: Check the notes or the error of each file.
	checkMIDICases(t, []midiCase{
		{"a track longer than 2^32 ticks is an error that names the first such track, also track 0 after its last note", smfFile(96, past2To32+endOfTrack, past2To32+endOfTrack), anyPart, "error: MIDI track 0 is longer"},
		{"a track longer than 2^32 ticks with no end-of-track event is an error", smfFile(96, past2To32), anyPart, "error: MIDI track 0 is longer"},
		{"a track that passes 2^32 ticks only at its end-of-track event is an error", smfFile(960, noteOn(0, 0, 72)+noteOff(10, 0, 72)+strings.Repeat(longText, 16)+event(100, "\xff\x2f\x00")), anyPart, "error: MIDI track 0 is longer"},
		{"a track of 2^32-1 ticks plays", smfFile(96, upTo2To32Minus1, upTo2To32Minus1), anyPart, "60:500"},
		{"a tempo event changes the time from its own tick on, not before", smfFile(480, noteOn(0, 0, 60)+tempoEvent(479, 60)+noteOff(1, 0, 60)+tempoEvent(1, 30)+endOfTrack), anyPart, "60:501"},
		{"a tempo event with 128 data bytes is read as gomidi reads it", smfFile(96, "\x00\xff\x51\x81\x00\xff\xff"+strings.Repeat("\x00", 126)+c4+endOfTrack), anyPart, "60:66"},
		{"a tempo event with no data is an error", smfFile(960, noteOn(0, 0, 72)+event(10, "\xff\x51\x00")+noteOff(10, 0, 72)+noteOn(0, 0, 74)+noteOff(10, 0, 74)+endOfTrack), anyPart, "error: tempo events"},
		{"a file starts with MThd", withByte(0, 'X'), anyPart, "error: no MThd chunk"},
		{"a file of only the chunk type is an error", []byte("MThd"), anyPart, "error: no MThd chunk"},
		{"SMPTE time and no tracks is an error", []byte("MThd\x00\x00\x00\x06\x00\x0000\xe00"), anyPart, "error: SMPTE time"},
		{"a cut division is an error", []byte("MThd\x00\x00\x00\x06\x00\x0100\x81"), anyPart, "error: SMPTE time"},
		{"a file of format 2 plays", withByte(9, 2), anyPart, fullNotes},
		{"tracks past the count in the header are ignored", withByte(11, 2), MIDIOptions{Track: 2, Channel: -1}, "error: no notes in MIDI track 2"},
		{"track chunk 32767 is read", c4AfterEmptyTracks(math.MaxInt16), anyPart, "60:500"},
		{"track chunk 65537 is an error, not chunk 1 after a wrap at 65536", c4AfterEmptyTracks(65537), anyPart, "error: more than 32767 track chunks"},
		{"a 0x80 byte inside a delta time continues it", smfFile(96, noteOn(0, 0, 60)+"\x81\x80\x00\x80\x3c\x00"+endOfTrack), anyPart, "60:85333"},
		{"status byte 0xEF is a pitch bend on channel 16, not a data byte", smfFile(96, noteOn(0, 0, 60)+"\x00\xef\x00\x40"+noteOff(96, 0, 60)+endOfTrack), anyPart, "60:500"},
		{"a file that ends after a delta time keeps the notes before it", smfFile(96, c4+"\x00"), anyPart, "60:500"},
		{"a track that fills the file and ends inside a delta time keeps the notes before it", smfFile(96, c4+"\x81"), anyPart, "60:500"},
		{"a file that ends after the length of a track chunk keeps the notes before it", append(bytes.Clone(full), "MTrk\x00\x00\x00\x04"...), anyPart, fullNotes},
		{"a chunk that claims more bytes than the file has ends the file", append(bytes.Clone(full), "XXXX\x00\x00\x00\x10ab"...), anyPart, fullNotes},
		{"a note with no note off ends at the end-of-track event, also in the last bytes of the file", smfFile(96, noteOn(0, 0, 60)+event(96, "\xff\x2f\x00")), anyPart, "60:500"},
		{"an event that claims more bytes than the file has is dropped with its delta time", smfFile(96, c4+noteOn(0, 0, 62)+"\x60\xff\x01\x05x"), anyPart, "60:500"},
		{"a text event of 2^28-1 bytes ends the file without a big allocation", smfFile(96, c4Running+"\x00\xff\x01\xff\xff\xff\x7f"), anyPart, "60:500"},
		{"a sysex of 2^28-1 bytes ends the file without a big allocation", smfFile(96, c4Running+"\x00\xf0\xff\xff\xff\x7f"), anyPart, "60:500"},
		{"2^28 bytes in a 5-byte length end the file without a big allocation", smfFile(96, c4Running+"\x00\xff\x01\x81\x80\x80\x80\x00"), anyPart, "60:500"},
		{"a long text after a data byte after a lyric ends the file without a big allocation", smfFile(96, c4Running+"\x00\xff\x05\x01x\x00\x3c\x00\x00\xff\x01\xff\xff\x7f"), anyPart, "60:500"},
		{"a long text after status F4, not allowed in a file, ends the file without a big allocation", smfFile(96, c4Running+"\x00\xf4\x00\x00\xff\x01\xff\xff\x7f"), anyPart, "60:500"},
	})
}

func TestFromMIDIChunkLengthOf2To31OrMoreEndsAtTheFileEnd(t *testing.T) {
	c4, d4 := noteOn(0, 0, 60)+noteOff(96, 0, 60), noteOn(96, 0, 62)+noteOff(96, 0, 62)
	var cases []midiCase
	for _, length := range []uint32{0x80000000, 0xFFFFFFF8, 0xFFFFFFFF} {
		for chunk, want := range map[string]string{"MTrk": "60:500 62:500", "XFIL": "60:500"} {
			file := smfFile(96, c4, d4)
			lastChunk := file[len(file)-len("MTrk")-4-len(d4):]
			copy(lastChunk, chunk)
			binary.BigEndian.PutUint32(lastChunk[4:], length)
			name := fmt.Sprintf("%s of %#x bytes: the length must not wrap to a negative int", chunk, length)
			cases = append(cases, midiCase{name, file, MIDIOptions{Track: -1, Channel: 0}, want})
		}
	}
	checkMIDICases(t, cases)
}

func TestFromMIDIMetaEventsDoNotChangeTheNotes(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for trial := range 200 {
		// Step 1: Build one track with text events and one without.
		var plain, withMeta string
		status := byte(0)
		for range 2 + r.IntN(20) {
			ev := []byte{byte(r.IntN(100)), 0x90 | byte(r.IntN(2)), byte(48 + r.IntN(24)), byte(r.IntN(2) * 100)}
			if r.IntN(3) == 0 {
				ev[1] &^= 0x10
			}
			if r.IntN(2) == 0 {
				withMeta += event(0, "\xff\x01\x00")
			}
			runningStatus := ev[1] == status
			status = ev[1]
			if runningStatus {
				ev = slices.Delete(ev, 1, 2)
			}
			plain += string(ev)
			withMeta += string(ev)
		}
		// Step 2: Compare the notes and errors of the two files.
		want, wantErr := fromMIDI(t, smfFile(96, plain+endOfTrack), anyPart)
		got, err := fromMIDI(t, smfFile(96, withMeta+endOfTrack), anyPart)
		if !slices.Equal(got, want) || fmt.Sprint(err) != fmt.Sprint(wantErr) {
			t.Fatalf("trial %d: text events change the notes from %s (%v) to %s (%v); running status must stay after a meta event", trial, short(want), wantErr, short(got), err)
		}
	}
}

func TestFromMIDITimesMatchTheTicks(t *testing.T) {
	const ppq, longestDelta = 96, 0x0FFFFFFF
	ms := func(ticks uint64) int64 { return int64(math.Round(float64(ticks) * 500 / ppq)) }
	r := rand.New(rand.NewPCG(13, 14))
	checked := 0
	for trial := range 300 {
		// Step 1: Build random notes and gaps and their lengths at 120 BPM.
		var trk string
		var want []string
		var ticks uint64
		for k := range 1 + r.IntN(6) {
			start, parts := ticks, r.IntN(4)
			pastTwoTo32Ticks := trial%3 == 0 && k == 1
			if pastTwoTo32Ticks {
				parts = 17
			}
			for range parts {
				part := uint32(r.IntN(2000))
				if pastTwoTo32Ticks {
					part = longestDelta
				}
				start += uint64(part)
				trk += event(part, "\xff\x01\x00")
			}
			if start > ticks && k > 0 {
				want = append(want, fmt.Sprintf("R:%d", ms(start)-ms(ticks)))
			}
			length, key := uint32(1+r.IntN(4*ppq)), uint8(60+k)
			trk += noteOn(0, 0, key) + noteOff(length, 0, key)
			ticks = start + uint64(length)
			want = append(want, fmt.Sprintf("%d:%d", key, ms(ticks)-ms(start)))
		}
		// Step 2: Compare the notes of FromMIDI with the lengths.
		notes, err := fromMIDI(t, smfFile(ppq, trk+endOfTrack), anyPart)
		if err != nil {
			continue
		}
		checked++
		if short(notes) != strings.Join(want, " ") {
			t.Fatalf("trial %d: FromMIDI = %s, want %s at 120 BPM, or an error", trial, short(notes), strings.Join(want, " "))
		}
	}
	// Step 3: Check that enough files gave notes.
	if checked < 150 {
		t.Errorf("only %d of 300 files gave notes; the test needs more", checked)
	}
}

func TestFromMIDITimeSumsEachTempo(t *testing.T) {
	const ppq = 480
	usPerQuarter := func(bpm int) int { return int(math.Round(6e7 / float64(bpm))) }
	ms := func(us int) int { return int(math.Round(float64(us) / 1000)) }
	trk := tempoEvent(0, 121) + noteOn(0, 0, 60) + noteOff(1, 0, 60) + tempoEvent(ppq-1, 122)
	total := usPerQuarter(121) + usPerQuarter(122)
	for bpm := 123; bpm <= 180; bpm++ {
		trk += tempoEvent(ppq, bpm)
		total += usPerQuarter(bpm)
	}
	trk += noteOn(ppq, 0, 72) + noteOff(ppq, 0, 72) + endOfTrack
	want := fmt.Sprintf("60:1 R:%d 72:%d", ms(total)-1, ms(total+usPerQuarter(180))-ms(total))
	checkMIDICases(t, []midiCase{{"a quarter at each of 121 to 180 BPM", smfFile(ppq, trk), anyPart, want}})
}

func TestFromMIDILaterTempoAtTheSameTickWins(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 22))
	const ppq = 480
	for trial := range 200 {
		// Step 1: Build two tracks of random tempo events on quarter notes.
		var tracks []string
		var newBPM [16]int
		for range 2 {
			trk, quarter := "", 0
			for range 4 + r.IntN(12) {
				step := r.IntN(2)
				quarter += step
				newBPM[quarter] = 40 + r.IntN(200)
				trk += tempoEvent(uint32(step*ppq), newBPM[quarter])
			}
			tracks = append(tracks, trk+endOfTrack)
		}
		// Step 2: Add a track with a note on each quarter note.
		lead, start, bpm := "", 0.0, 120
		var want []int
		for quarter := range newBPM {
			bpm = cmp.Or(newBPM[quarter], bpm)
			end, key := start+60000/float64(bpm), uint8(60+quarter)
			lead += noteOn(0, 0, key) + noteOff(ppq, 0, key)
			want = append(want, int(math.Round(end)-math.Round(start)))
			start = end
		}
		// Step 3: Compare the notes of FromMIDI with the lengths.
		notes, err := fromMIDI(t, smfFile(ppq, append(tracks, lead+endOfTrack)...), MIDIOptions{Track: 2, Channel: 0})
		within1ms := func(n Note, ms int) bool { return abs(int(n.Duration.Milliseconds())-ms) <= 1 }
		if err != nil || !slices.EqualFunc(notes, want, within1ms) {
			t.Fatalf("trial %d: FromMIDI = %s, %v; want lengths %v ms: at equal ticks, the tempo event that comes later in the file wins", trial, short(notes), err, want)
		}
	}
}

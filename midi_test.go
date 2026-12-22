package piezotone

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gitlab.com/gomidi/midi/v2"
	"gitlab.com/gomidi/midi/v2/smf"
)

// testSMF returns a MIDI file of 480 ticks per quarter note with 4 tracks:
// tempo, a lead on channel 0, bass on channel 1 and drums.
func testSMF(t *testing.T) []byte {
	t.Helper()
	var tempo, lead, bass, drums smf.Track
	tempo.Add(0, smf.MetaTempo(120))
	tempo.Close(0)

	lead.Add(0, midi.NoteOn(0, 72, 100))
	lead.Add(0, midi.NoteOn(0, 79, 100))
	lead.Add(240, midi.NoteOff(0, 79))
	lead.Add(240, midi.NoteOff(0, 72))
	lead.Add(0, midi.NoteOn(0, 74, 100))
	lead.Add(240, midi.NoteOff(0, 74))
	lead.Add(240, midi.NoteOn(0, 76, 100))
	lead.Add(480, midi.NoteOn(0, 76, 0))
	lead.Add(0, midi.NoteOn(0, 76, 100))
	lead.Add(240, midi.NoteOff(0, 76))
	lead.Close(0)

	bass.Add(0, midi.NoteOn(1, 48, 100))
	bass.Add(480, midi.NoteOff(1, 48))
	bass.Add(0, midi.NoteOn(1, 43, 100))
	bass.Add(480, midi.NoteOff(1, 43))
	bass.Close(0)

	for range 10 {
		drums.Add(0, midi.NoteOn(9, 36, 100))
		drums.Add(120, midi.NoteOff(9, 36))
	}
	drums.Close(0)

	return encodeSMF(t, 480, tempo, lead, bass, drums)
}

// encodeSMF returns tracks as a MIDI file of ppq ticks per quarter note.
func encodeSMF(t testing.TB, ppq uint16, tracks ...smf.Track) []byte {
	t.Helper()
	s := smf.New()
	s.TimeFormat = smf.MetricTicks(ppq)
	for _, tr := range tracks {
		if err := s.Add(tr); err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if _, err := s.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// short returns notes as text: key:ms, or R:ms for a rest.
func short(notes []Note) string {
	var b strings.Builder
	for i, n := range notes {
		if i > 0 {
			b.WriteByte(' ')
		}
		if n.MIDI == Rest {
			b.WriteString("R")
		} else {
			b.WriteString(strconv.Itoa(n.MIDI))
		}
		fmt.Fprintf(&b, ":%d", n.Duration.Milliseconds())
	}
	return b.String()
}

func TestFromMIDI(t *testing.T) {
	tests := []struct {
		name string
		o    MIDIOptions
		want string
	}{
		{"auto picks the lead, the top note of a chord and a repeated note twice", MIDIOptions{Track: -1, Channel: -1}, "79:250 72:250 74:250 R:250 76:500 76:250"},
		{"track flag", MIDIOptions{Track: 2, Channel: -1}, "48:500 43:500"},
		{"channel flag", MIDIOptions{Track: -1, Channel: 1}, "48:500 43:500"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			notes, err := FromMIDI(bytes.NewReader(testSMF(t)), tc.o)
			if err != nil {
				t.Fatal(err)
			}
			if got := short(notes); got != tc.want {
				t.Errorf("notes = %q, want %q", got, tc.want)
			}
			checkTimes(t, notes)
		})
	}
}

func TestFromMIDIErrors(t *testing.T) {
	if _, err := FromMIDI(bytes.NewReader(testSMF(t)), MIDIOptions{Track: 7, Channel: -1}); err == nil {
		t.Error("track 7: no error")
	}
	if _, err := FromMIDI(bytes.NewReader([]byte("MThd")), MIDIOptions{Track: -1, Channel: -1}); err == nil {
		t.Error("short file: no error")
	}
}

func TestFromMIDIBadHeaders(t *testing.T) {
	for name, h := range map[string]string{
		"SMPTE time and no tracks": "MThd\x00\x00\x00\x06\x00\x0000\xe00",
		"cut division":             "MThd\x00\x00\x00\x06\x00\x0100\x81",
	} {
		if _, err := FromMIDI(strings.NewReader(h), MIDIOptions{Track: -1, Channel: -1}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestFromMIDIGraceNoteUnder1ms(t *testing.T) {
	var tr smf.Track
	tr.Add(0, midi.NoteOn(0, 72, 100))
	tr.Add(1, midi.NoteOn(0, 79, 100))
	tr.Add(1, midi.NoteOff(0, 79))
	tr.Add(958, midi.NoteOff(0, 72))
	tr.Close(0)
	notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 960, tr)), MIDIOptions{Track: -1, Channel: -1})
	if got := short(notes); err != nil || got != "72:500" {
		t.Errorf("FromMIDI = %s, %v; want 72:500", got, err)
	}
}

func TestFromMIDIAllNotesUnder1ms(t *testing.T) {
	var tr smf.Track
	tr.Add(0, midi.NoteOn(0, 72, 100))
	tr.Add(1, midi.NoteOff(0, 72))
	tr.Close(0)
	if notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 9600, tr)), MIDIOptions{Track: -1, Channel: -1}); err == nil {
		t.Errorf("FromMIDI = %q, no error", short(notes))
	}
}

func TestFromMIDIPast2To32Ticks(t *testing.T) {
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

func TestFromMIDITempoWithNoData(t *testing.T) {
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

func TestFromMIDIRunningStatusAfterMeta(t *testing.T) {
	const (
		c4On, c4OffByRunningStatus = "\x00\x90\x3c\x64", "\x60\x3c\x00"
		d4On, d4OffByRunningStatus = "\x00\x90\x3e\x64", "\x60\x3e\x00"
		lyricX, lyricY             = "\x00\xff\x05\x01x", "\x00\xff\x05\x01y"
		e4After384Ticks            = "\x83\x00\x90\x40\x64\x60\x40\x00"
		endOfTrack                 = "\x00\xff\x2f\x00"
	)
	trk := c4On + lyricX + c4OffByRunningStatus + d4On + lyricY + d4OffByRunningStatus + e4After384Ticks + endOfTrack
	smf := "MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk\x00\x00\x00" + string(rune(len(trk))) + trk
	notes, err := FromMIDI(strings.NewReader(smf), MIDIOptions{Track: -1, Channel: -1})
	if got := short(notes); err != nil || got != "60:500 62:500 R:2000 64:500" {
		t.Errorf("FromMIDI = %s, %v", got, err)
	}
}

func TestFromMIDIHugeEvent(t *testing.T) {
	const c4For96Ticks = "\x00\x90\x3c\x64\x60\x3c\x00"
	for name, bad := range map[string]string{
		"text event of 2^28-1 bytes":                       "\x00\xff\x01\xff\xff\xff\x7f",
		"sysex of 2^28-1 bytes":                            "\x00\xf0\xff\xff\xff\x7f",
		"2^28 bytes in a 5-byte length":                    "\x00\xff\x01\x81\x80\x80\x80\x00",
		"long text after a data byte after a lyric":        "\x00\xff\x05\x01x\x00\x3c\x00\x00\xff\x01\xff\xff\x7f",
		"long text after status F4, not allowed in a file": "\x00\xf4\x00\x00\xff\x01\xff\xff\x7f",
	} {
		trk := c4For96Ticks + bad
		b := "MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk\x00\x00\x00" + string(rune(len(trk))) + trk
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		notes, err := FromMIDI(strings.NewReader(b), MIDIOptions{Track: -1, Channel: -1})
		runtime.ReadMemStats(&m1)
		if mb := (m1.TotalAlloc - m0.TotalAlloc) >> 20; mb > 1 || short(notes) != "60:500" {
			t.Errorf("%s: FromMIDI = %s, %v; %d MB allocated", name, short(notes), err, mb)
		}
	}
}

func TestFromMIDIFileEndsInsideLastTrack(t *testing.T) {
	full := testSMF(t)
	want, _ := FromMIDI(bytes.NewReader(full), MIDIOptions{Track: -1, Channel: -1})
	got, err := FromMIDI(bytes.NewReader(full[:len(full)-4]), MIDIOptions{Track: -1, Channel: -1})
	if err != nil || short(got) != short(want) {
		t.Errorf("FromMIDI = %s, %v; want %s", short(got), err, short(want))
	}
}

func TestFromMIDITempoChanges(t *testing.T) {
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

// partTrack returns a track of n notes of 100 ticks on channel ch. The
// keys go up from low in 5 steps and start again. With chord, each note
// is a major triad. A name that is not empty becomes the track name.
func partTrack(name string, ch uint8, n int, low uint8, chord bool) smf.Track {
	var tr smf.Track
	if name != "" {
		tr.Add(0, smf.MetaTrackSequenceName(name))
	}
	for i := range n {
		k := low + uint8(i%5)
		keys := []uint8{k}
		if chord {
			keys = []uint8{k, k + 4, k + 7}
		}
		for _, key := range keys {
			tr.Add(0, midi.NoteOn(ch, key, 100))
		}
		for j, key := range keys {
			delta := uint32(0)
			if j == 0 {
				delta = 100
			}
			tr.Add(delta, midi.NoteOff(ch, key))
		}
	}
	tr.Close(0)
	return tr
}

func BenchmarkFromMIDI(b *testing.B) {
	var tempo smf.Track
	for i := range 100 {
		tempo.Add(480, smf.MetaTempo(float64(100+i)))
	}
	tempo.Close(0)
	tracks := []smf.Track{tempo}
	for ch := range uint8(10) {
		tracks = append(tracks, partTrack("", ch, 300, 40+3*ch, ch%2 == 1))
	}
	file := encodeSMF(b, 480, tracks...)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := FromMIDI(bytes.NewReader(file), MIDIOptions{Track: -1, Channel: -1}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestFromMIDIPicksTheTune(t *testing.T) {
	tune := partTrack("", 0, 40, 72, false)
	pads := partTrack("", 1, 60, 55, true)
	bass := partTrack("", 2, 80, 36, false)
	vocal := partTrack("Lead Vocal", 3, 30, 60, true)
	for _, tc := range []struct {
		name   string
		tracks []smf.Track
		first  int
	}{
		{"one note at a time above middle C beats busier chords and bass", []smf.Track{pads, bass, tune}, 72},
		{"a track named like a lead wins, also with chords", []smf.Track{pads, tune, vocal}, 67},
	} {
		notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 480, tc.tracks...)), MIDIOptions{Track: -1, Channel: -1})
		if err != nil || notes[0].MIDI != tc.first {
			t.Errorf("%s: FromMIDI = %s, %v; want %d first", tc.name, short(notes[:min(3, len(notes))]), err, tc.first)
		}
	}
}

func TestFromMIDISameKeyStartingLaterOnAnotherChannelStrikesAgain(t *testing.T) {
	var tr smf.Track
	tr.Add(0, midi.NoteOn(0, 72, 100))
	tr.Add(480, midi.NoteOn(1, 72, 100))
	tr.Add(480, midi.NoteOff(0, 72))
	tr.Add(480, midi.NoteOff(1, 72))
	tr.Close(0)
	notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 480, tr)), MIDIOptions{Track: 0, Channel: -1})
	if got := short(notes); err != nil || got != "72:500 72:1000" {
		t.Errorf("FromMIDI = %s, %v; want 72:500 72:1000", got, err)
	}
}

func TestFromMIDILowerNoteStartingLaterDoesNotSound(t *testing.T) {
	var tr smf.Track
	tr.Add(0, midi.NoteOn(0, 79, 100))
	tr.Add(480, midi.NoteOn(1, 72, 100))
	tr.Add(480, midi.NoteOff(1, 72))
	tr.Add(480, midi.NoteOff(0, 79))
	tr.Close(0)
	notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 480, tr)), MIDIOptions{Track: 0, Channel: -1})
	if got := short(notes); err != nil || got != "79:1500" {
		t.Errorf("FromMIDI = %s, %v; want 79:1500", got, err)
	}
}

func TestFromMIDIPickTieGoesToTheLowerTrack(t *testing.T) {
	first := partTrack("", 0, 10, 72, false)
	second := partTrack("", 1, 10, 60, false)
	for range 20 {
		notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 480, first, second)), MIDIOptions{Track: -1, Channel: -1})
		if err != nil || notes[0].MIDI != 72 {
			t.Fatalf("FromMIDI = %s, %v; want track 0 (72 first) at equal note counts", short(notes[:min(3, len(notes))]), err)
		}
	}
}

func TestFromMIDINoteWithNoNoteOff(t *testing.T) {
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

// skylineByScan is the reference for skyline: at each tick, it scans all
// notes for the highest one that sounds.
func skylineByScan(sel []span, times []int64, ms []int) []step {
	var notes []step
	last := -1
	for i, t := range times[:len(times)-1] {
		// Step 1: Scan all notes for the highest one that sounds.
		top := -1
		for j, sp := range sel {
			sounds := sp.onTick <= t && t < sp.offTick
			above := top < 0 || sp.key > sel[top].key || sp.key == sel[top].key && sp.onTick > sel[top].onTick
			if sounds && above {
				top = j
			}
		}
		// Step 2: Extend the last step, or add a note or a rest.
		d := ms[i+1] - ms[i]
		if d == 0 {
			continue
		}
		if len(notes) > 0 && top == last {
			notes[len(notes)-1].ms += d
			continue
		}
		if top < 0 {
			notes = append(notes, step{Rest, d})
		} else {
			notes = append(notes, step{sel[top].key, d})
		}
		last = top
	}
	return notes
}

func TestSkylineMatchesScan(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for trial := range 2000 {
		sel := make([]span, 1+rng.IntN(60))
		for i := range sel {
			on := 10 * rng.Int64N(50)
			sel[i] = span{key: 60 + rng.IntN(5), onTick: on, offTick: on + 10*(1+rng.Int64N(8))}
		}
		var times []int64
		for _, sp := range sel {
			times = append(times, sp.onTick, sp.offTick)
		}
		slices.Sort(times)
		times = slices.Compact(times)
		ms := make([]int, len(times))
		for i, tick := range times {
			ms[i] = int(tick / 30)
		}
		want := skylineByScan(sel, times, ms)
		if got := skyline(slices.Clone(sel), times, ms); !slices.Equal(got, want) {
			t.Fatalf("trial %d: spans %v\ngot  %v\nwant %v", trial, sel, got, want)
		}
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
		oneTrack := func(trk string) string {
			return "MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk" + string(binary.BigEndian.AppendUint32(nil, uint32(len(trk)))) + trk
		}
		want, wantErr := FromMIDI(strings.NewReader(oneTrack(plain.String()+endOfTrack)), MIDIOptions{Track: -1, Channel: -1})
		got, err := FromMIDI(strings.NewReader(oneTrack(withMeta.String()+endOfTrack)), MIDIOptions{Track: -1, Channel: -1})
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
		smf := "MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00" + string(rune(ppq)) + "MTrk" + string(binary.BigEndian.AppendUint32(nil, uint32(trk.Len()+len(endOfTrack)))) + trk.String() + endOfTrack
		notes, err := FromMIDI(strings.NewReader(smf), MIDIOptions{Track: -1, Channel: -1})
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

func TestFromMIDIManyHeldNotesOnOneChannelOfAllTracks(t *testing.T) {
	var tracks []smf.Track
	for i := range 160 {
		var tr smf.Track
		tr.Add(uint32(i*128), midi.NoteOn(0, 0, 100))
		for k := 1; k < 128; k++ {
			tr.Add(1, midi.NoteOn(0, uint8(k), 100))
		}
		tr.Close(uint32(100000 - i*128 - 127))
		tracks = append(tracks, tr)
	}
	b := encodeSMF(t, 480, tracks...)
	start := time.Now()
	notes, err := FromMIDI(bytes.NewReader(b), MIDIOptions{Track: -1, Channel: 0})
	if took := time.Since(start); err != nil || took > 300*time.Millisecond {
		t.Errorf("20480 held notes in a %d KB file: %d notes, %v, in %v; want under 300 ms: the skyline must not scan all held notes at each event", len(b)>>10, len(notes), err, took)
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

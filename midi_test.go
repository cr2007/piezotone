package piezotone

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"math/bits"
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

// oneTrackSMF returns a MIDI file of format 0 with the track chunk trk, at
// 96 ticks per quarter note.
func oneTrackSMF(trk string) []byte {
	return append(binary.BigEndian.AppendUint32([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk"), uint32(len(trk))), trk...)
}

// c4ThenText returns a file of 2 equal tracks at 96 ticks per quarter
// note: C4 for noteTicks, then a text event after each of textDeltas.
func c4ThenText(t testing.TB, noteTicks uint32, textDeltas ...uint32) []byte {
	t.Helper()
	var tr smf.Track
	tr.Add(0, midi.NoteOn(0, 60, 100))
	tr.Add(noteTicks, midi.NoteOff(0, 60))
	for _, d := range textDeltas {
		tr.Add(d, smf.MetaText("x"))
	}
	tr.Close(0)
	return encodeSMF(t, 96, tr, tr)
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

// checkNotes checks that FromMIDI gives want for file and o. A want of
// "error: x" asks for an error that contains x.
func checkNotes(t *testing.T, file []byte, o MIDIOptions, want string) {
	t.Helper()
	notes, err := FromMIDI(bytes.NewReader(file), o)
	if wantErr, ok := strings.CutPrefix(want, "error: "); ok {
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("FromMIDI = %s, %v; want an error with %q", short(notes), err, wantErr)
		}
		return
	}
	if got := short(notes); err != nil || got != want {
		t.Errorf("FromMIDI = %s, %v; want %s", got, err, want)
	}
}

func TestFromMIDIOptions(t *testing.T) {
	tests := []struct {
		name string
		o    MIDIOptions
		want string
	}{
		{"auto picks the lead, the top note of a chord and a repeated note twice", MIDIOptions{Track: -1, Channel: -1}, "79:250 72:250 74:250 R:250 76:500 76:250"},
		{"track 2 takes the notes of track 2 only", MIDIOptions{Track: 2, Channel: -1}, "48:500 43:500"},
		{"channel 1 takes the notes of channel 1 in all tracks", MIDIOptions{Track: -1, Channel: 1}, "48:500 43:500"},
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
			checkMelody(t, notes)
		})
	}
}

func TestFromMIDIEdgeCases(t *testing.T) {
	const endOfTrack = "\x00\xff\x2f\x00"
	anyPart := MIDIOptions{Track: -1, Channel: -1}
	twoChannels := oneTrackSMF("\x00\x90\x3c\x64\x60\x80\x3c\x00" + "\x00\x91\x48\x64\x60\x81\x48\x00" + "\x00\x91\x4a\x64\x60\x81\x4a\x00" + endOfTrack)
	for _, tc := range []struct {
		name string
		file []byte
		o    MIDIOptions
		want string
	}{
		{"a note that ends at 24 h plays", c4ThenText(t, 96*2*3600*24), anyPart, "60:86400000"},
		{"a note that ends 1 tick after 24 h is an error", c4ThenText(t, 96*2*3600*24+1), anyPart, "error: 24 h"},
		{"channel 0 with any track takes the notes of channel 0, not the pick", twoChannels, MIDIOptions{Track: -1, Channel: 0}, "60:500"},
		{"the pick counts the notes of each channel of a track apart", twoChannels, anyPart, "72:500 74:500"},
		{"track 0 takes the notes of track 0 only", testSMF(t), MIDIOptions{Track: 0, Channel: -1}, "error: no notes in MIDI track 0"},
		{"a file with no notes names no track in the error", oneTrackSMF(endOfTrack), anyPart, "error: track -1, channel -1"},
		{"a note that ends at its start tick is dropped, also at tick 0", oneTrackSMF("\x00\x90\x3c\x64\x00\x80\x3c\x00\x60\x90\x3e\x64\x60\x80\x3e\x00" + endOfTrack), anyPart, "62:500"},
		{"a track that the file does not have is an error", testSMF(t), MIDIOptions{Track: 7, Channel: -1}, "error: no notes in MIDI track 7"},
	} {
		t.Run(tc.name, func(t *testing.T) { checkNotes(t, tc.file, tc.o, tc.want) })
	}
}

func TestFromMIDIGraceNoteUnder1msDoesNotCutTheNote(t *testing.T) {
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

func TestFromMIDIAllNotesUnder1msIsAnError(t *testing.T) {
	var tr smf.Track
	tr.Add(0, midi.NoteOn(0, 72, 100))
	tr.Add(1, midi.NoteOff(0, 72))
	tr.Close(0)
	if notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 9600, tr)), MIDIOptions{Track: -1, Channel: -1}); err == nil {
		t.Errorf("FromMIDI = %q, no error", short(notes))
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

func TestFromMIDIIgnoresTheTitleOfAFormat0File(t *testing.T) {
	const endOfTrack = 1
	chords := partTrack("Leader of the Band", 1, 60, 55, true)
	oneTrack := append(chords[:len(chords)-endOfTrack], partTrack("", 0, 40, 72, false)...)
	file := encodeSMF(t, 480, oneTrack)
	if format := binary.BigEndian.Uint16(file[8:]); format != 0 {
		t.Fatalf("the test file has format %d, want 0", format)
	}
	got, err := FromMIDI(bytes.NewReader(file), MIDIOptions{Track: -1, Channel: -1})
	want, wantErr := FromMIDI(bytes.NewReader(file), MIDIOptions{Track: -1, Channel: 0})
	if err != nil || wantErr != nil || !slices.Equal(got, want) {
		t.Errorf("FromMIDI = %s, %v; want the tune on channel 0: the track name of a format 0 file is the title of the song, not the name of a part", short(got[:min(3, len(got))]), err)
	}
}

func TestFromMIDIPickRulesIncludeTheirLimits(t *testing.T) {
	// Step 1: Build a line of 18 notes, then 2 notes that sound together.
	line := func(key uint8, togetherTicks uint32) smf.Track {
		var tr smf.Track
		for range 18 {
			tr.Add(0, midi.NoteOn(0, key, 100))
			tr.Add(50, midi.NoteOff(0, key))
		}
		tr.Add(0, midi.NoteOn(0, key, 100))
		tr.Add(0, midi.NoteOn(0, key+1, 100))
		tr.Add(togetherTicks, midi.NoteOff(0, key))
		tr.Add(0, midi.NoteOff(0, key+1))
		tr.Close(0)
		return tr
	}
	var middleC smf.Track
	for range 20 {
		middleC.Add(0, midi.NoteOn(0, 60, 100))
		middleC.Add(50, midi.NoteOff(0, 60))
	}
	middleC.Close(0)
	// Step 2: Check that each limit itself still meets its rule.
	busyChords := partTrack("", 1, 60, 40, true)
	for _, tc := range []struct {
		name  string
		track smf.Track
		picks bool
	}{
		{"a named lead of 20 notes", partTrack("Melody", 0, 20, 30, false), true},
		{"a named lead of 19 notes", partTrack("Melody", 0, 19, 30, false), false},
		{"a line of 20 notes", partTrack("", 0, 20, 72, false), true},
		{"a line of 19 notes", partTrack("", 0, 19, 72, false), false},
		{"a line with one voice for 90% of its time", line(72, 100), true},
		{"a line with one voice for less than 90% of its time", line(72, 101), false},
		{"a line with a mean key of 60", middleC, true},
		{"a line with a mean key of 59", partTrack("", 0, 20, 57, false), false},
	} {
		file := encodeSMF(t, 480, busyChords, tc.track)
		got, err := FromMIDI(bytes.NewReader(file), MIDIOptions{Track: -1, Channel: -1})
		want, wantErr := FromMIDI(bytes.NewReader(file), MIDIOptions{Track: 1, Channel: -1})
		if err != nil || wantErr != nil || slices.Equal(got, want) != tc.picks {
			t.Errorf("%s, next to 60 chords: FromMIDI = %s, %v; want the line: %v (docs/adr/0001)", tc.name, short(got[:min(3, len(got))]), err, tc.picks)
		}
	}
}

func TestFromMIDIPickTieGoesToTheLowerTrack(t *testing.T) {
	first := partTrack("", 0, 10, 72, false)
	second := partTrack("", 1, 10, 60, false)
	notes, err := FromMIDI(bytes.NewReader(encodeSMF(t, 480, first, second)), MIDIOptions{Track: -1, Channel: -1})
	if err != nil || notes[0].MIDI != 72 {
		t.Errorf("FromMIDI = %s, %v; want track 0 (72 first) at equal note counts", short(notes[:min(3, len(notes))]), err)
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

func TestFromMIDIManyHeldNotesTakeUnder300ms(t *testing.T) {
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

func TestFromMIDIManyHeldNotesOfOneKeyTakeUnder2s(t *testing.T) {
	const holders, ticks = 8000, 100000
	var tracks []smf.Track
	for range holders {
		var tr smf.Track
		tr.Add(0, midi.NoteOn(0, 127, 100))
		tr.Close(ticks)
		tracks = append(tracks, tr)
	}
	var tune smf.Track
	for range ticks / 2 {
		tune.Add(1, midi.NoteOn(0, 60, 100))
		tune.Add(1, midi.NoteOff(0, 60))
	}
	tune.Close(0)
	b := encodeSMF(t, 480, append(tracks, tune)...)
	start := time.Now()
	notes, err := FromMIDI(bytes.NewReader(b), MIDIOptions{Track: -1, Channel: 0})
	if took := time.Since(start); err != nil || took > 2*time.Second {
		t.Errorf("%d notes held at key 127 over %d ticks in a %d KB file: %d notes, %v, in %v; want under 2 s: the top note must not scan all held notes of its key at each tick", holders, ticks, len(b)>>10, len(notes), err, took)
	}
}

// heldKeysByDelete is the reference for [heldKeys]: its top deletes the
// ended notes of the top key at each tick and scans back over the notes
// with the last start. It needs sel sorted by start tick with a stable sort.
type heldKeysByDelete struct {
	any   [2]uint64
	byKey [128][]int32
}

// add holds note j at key.
func (h *heldKeysByDelete) add(key int, j int32) {
	h.byKey[key] = append(h.byKey[key], j)
	h.any[key>>6] |= 1 << (key & 63)
}

// top returns the index in sel of the highest note that sounds at tick
// t, or -1 when no note sounds. At equal keys, the note that started
// last wins; at equal starts, the note that is first in sel.
func (h *heldKeysByDelete) top(sel []span, t int64) int {
	for w := len(h.any) - 1; w >= 0; w-- {
		for h.any[w] != 0 {
			key := w<<6 + bits.Len64(h.any[w]) - 1
			held := slices.DeleteFunc(h.byKey[key], func(j int32) bool { return sel[j].offTick <= t })
			h.byKey[key] = held
			if len(held) == 0 {
				h.any[w] &^= 1 << (key & 63)
				continue
			}
			lastStart := sel[held[len(held)-1]].onTick
			i := len(held) - 1
			for i > 0 && sel[held[i-1]].onTick == lastStart {
				i--
			}
			return int(held[i])
		}
	}
	return -1
}

// checkTopMatchesDelete checks at each start and end tick of sel that
// [heldKeys.top] gives the same note as [heldKeysByDelete.top]. Each one
// gets sel in the order that it needs.
func checkTopMatchesDelete(t testing.TB, sel []span) {
	t.Helper()
	// Step 1: Tag each note with its index and sort two copies.
	old := slices.Clone(sel)
	for i := range old {
		old[i].track = i
	}
	cur := slices.Clone(old)
	slices.SortStableFunc(old, func(a, b span) int { return cmp.Compare(a.onTick, b.onTick) })
	slices.SortFunc(cur, func(a, b span) int { return cmp.Or(cmp.Compare(a.onTick, b.onTick), cmp.Compare(b.track, a.track)) })
	var ticks []int64
	for _, sp := range sel {
		ticks = append(ticks, sp.onTick, sp.offTick)
	}
	slices.Sort(ticks)
	// Step 2: At each tick, hold the notes that start and compare tops.
	tag := func(s []span, j int) int {
		if j < 0 {
			return -1
		}
		return s[j].track
	}
	var oldHeld heldKeysByDelete
	var held heldKeys
	next := 0
	for _, tick := range slices.Compact(ticks) {
		for ; next < len(old) && old[next].onTick <= tick; next++ {
			oldHeld.add(old[next].key, int32(next))
			held.add(cur[next].key, int32(next))
		}
		got, want := tag(cur, held.top(cur, tick)), tag(old, oldHeld.top(old, tick))
		if got != want {
			t.Fatalf("%d notes, tick %d: top is note %d, want note %d", len(sel), tick, got, want)
		}
	}
}

func TestHeldKeysTopMatchesDelete(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for range 3000 {
		sel := make([]span, 1+rng.IntN(60))
		for i := range sel {
			on := rng.Int64N(8)
			sel[i] = span{key: 60 + rng.IntN(3), onTick: on, offTick: on + 1 + rng.Int64N(8)}
		}
		checkTopMatchesDelete(t, sel)
	}
}

func FuzzFromMIDI(f *testing.F) {
	s := testSMF(&testing.T{})
	f.Add(s)
	f.Add(s[:len(s)/2])
	f.Add([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk\x00\x00\x00\x04\x00\xff\x2f\x00"))
	oneTrack := func(division, trk string) []byte {
		return append(binary.BigEndian.AppendUint32([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01"+division+"MTrk"), uint32(len(trk))), trk...)
	}
	const ppq960, c4On, c4Off, d4On, d4Off, end = "\x03\xc0", "\x00\x90\x48\x64", "\x0a\x80\x48\x00", "\x00\x90\x4a\x64", "\x0a\x80\x4a\x00", "\x00\xff\x2f\x00"
	f.Add(oneTrack("\x00\x60", "\x00\x90\x3c\x64\x60\x3c\x00\x00\xff\x01\xff\xff\xff\x7f"))
	f.Add(oneTrack(ppq960, "\x00\x90\x48\x64\x01\x4f\x64\x01\x80\x4f\x00\x87\x3e\x48\x00"+end))
	f.Add(oneTrack(ppq960, c4On+c4Off+strings.Repeat("\xff\xff\xff\x7f\xff\x01\x01x", 17)+d4On+d4Off+end))
	f.Add(oneTrack(ppq960, c4On+"\x0a\xff\x51\x00"+c4Off+d4On+d4Off+end))
	f.Add([]byte("MThd\x00\x00\x00\x06\x00\x0000\xe00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		// Step 1: Add a channel with any track and a track with any channel.
		opts := []MIDIOptions{{Track: -1, Channel: -1}}
		s, err := readSMF(b)
		if err == nil && len(s.spans) > 0 {
			sp := s.spans[len(b)%len(s.spans)]
			opts = append(opts, MIDIOptions{Track: -1, Channel: sp.ch}, MIDIOptions{Track: sp.track, Channel: -1})
		}
		for _, o := range opts {
			// Step 2: Check the allocations and the melody.
			var m0, m1 runtime.MemStats
			runtime.ReadMemStats(&m0)
			notes, err := FromMIDI(bytes.NewReader(b), o)
			runtime.ReadMemStats(&m1)
			if alloc, budget := m1.TotalAlloc-m0.TotalAlloc, uint64(1<<20+256*len(b)); alloc > budget {
				t.Fatalf("%+v: a file of %d bytes allocated %d KB, more than %d KB", o, len(b), alloc>>10, budget>>10)
			}
			if err == nil {
				if len(notes) == 0 {
					t.Fatalf("%+v: no notes and no error", o)
				}
				checkMelody(t, notes)
			}
			// Step 3: Compare the top note with the reference on the selection.
			if s != nil {
				checkTopMatchesDelete(t, slices.DeleteFunc(slices.Clone(s.spans), func(sp span) bool {
					return o.Track >= 0 && sp.track != o.Track || o.Channel >= 0 && sp.ch != o.Channel || sp.offTick <= sp.onTick
				}))
			}
		}
	})
}

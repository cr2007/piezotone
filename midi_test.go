package piezotone

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cr2007/piezotone/internal/vlq"
)

const endOfTrack = "\x00\xff\x2f\x00"

// anyPart lets FromMIDI pick the part to play.
var anyPart = MIDIOptions{Track: -1, Channel: -1}

// smfFile returns a MIDI file of ppq ticks per quarter note with tracks as
// its track chunks. A file of one track has format 0, any other format 1.
func smfFile(ppq uint16, tracks ...string) []byte {
	b := []byte("MThd\x00\x00\x00\x06\x00\x01")
	if len(tracks) == 1 {
		b[9] = 0
	}
	b = binary.BigEndian.AppendUint16(b, uint16(len(tracks)))
	b = binary.BigEndian.AppendUint16(b, ppq)
	for _, trk := range tracks {
		b = append(binary.BigEndian.AppendUint32(append(b, "MTrk"...), uint32(len(trk))), trk...)
	}
	return b
}

// event returns the bytes of one track event: delta ticks, then data.
func event(delta uint32, data string) string {
	return string(vlq.Append(nil, delta)) + data
}

// noteOn returns the start of keys on channel ch, delta ticks after the
// event before. The keys after the first have running status.
func noteOn(delta uint32, ch uint8, keys ...uint8) string {
	return keyEvents(delta, 0x90|ch, 100, keys)
}

// noteOff returns the end of keys, in the form of [noteOn].
func noteOff(delta uint32, ch uint8, keys ...uint8) string {
	return keyEvents(delta, 0x80|ch, 0, keys)
}

// keyEvents returns one event with status and velocity for each of keys.
func keyEvents(delta uint32, status, velocity uint8, keys []uint8) string {
	var data []string
	for _, key := range keys {
		data = append(data, string([]byte{key, velocity}))
	}
	return event(delta, string([]byte{status})+strings.Join(data, "\x00"))
}

// tempoEvent returns a change to bpm, delta ticks after the event before.
func tempoEvent(delta uint32, bpm int) string {
	usPerQuarter := binary.BigEndian.AppendUint32(nil, uint32(math.Round(6e7/float64(bpm))))
	return event(delta, "\xff\x51\x03"+string(usPerQuarter[1:]))
}

// trackName returns the event that names a track.
func trackName(name string) string {
	return event(0, "\xff\x03"+string(rune(len(name)))+name)
}

// testSMF returns a MIDI file of 480 ticks per quarter note with 4 tracks:
// tempo, a lead on channel 0, bass on channel 1 and drums. The lead has a
// chord, running status and a note that velocity 0 ends.
func testSMF() []byte {
	const c5Off, e5Off, e5On = "\x48\x00", "\x4c\x00", "\x4c\x64"
	lead := noteOn(0, 0, 72, 79) + noteOff(240, 0, 79) + event(240, c5Off) + noteOn(0, 0, 74) + noteOff(240, 0, 74) +
		noteOn(240, 0, 76) + event(480, e5Off) + event(0, e5On) + noteOff(240, 0, 76)
	bass := noteOn(0, 1, 48) + noteOff(480, 1, 48) + noteOn(0, 1, 43) + noteOff(480, 1, 43)
	drums := strings.Repeat(noteOn(0, 9, 36)+noteOff(120, 9, 36), 10)
	return smfFile(480, tempoEvent(0, 120)+endOfTrack, lead+endOfTrack, bass+endOfTrack, drums+endOfTrack)
}

// short returns notes as text: key:ms, or R:ms for a rest.
func short(notes []Note) string {
	var parts []string
	for _, n := range notes {
		key := strconv.Itoa(n.MIDI)
		if n.MIDI == Rest {
			key = "R"
		}
		parts = append(parts, fmt.Sprintf("%s:%d", key, n.Duration.Milliseconds()))
	}
	return strings.Join(parts, " ")
}

// fromMIDI returns the result of [FromMIDI]. It fails t when FromMIDI
// allocates more than 1 MB and 256 bytes for each byte of file, or gives
// neither an error nor a good melody.
func fromMIDI(t *testing.T, file []byte, o MIDIOptions) ([]Note, error) {
	t.Helper()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	notes, err := FromMIDI(bytes.NewReader(file), o)
	runtime.ReadMemStats(&m1)
	if alloc, budget := m1.TotalAlloc-m0.TotalAlloc, uint64(1<<20+256*len(file)); alloc > budget {
		t.Fatalf("%+v: a file of %d bytes allocated %d KB, more than %d KB", o, len(file), alloc>>10, budget>>10)
	}
	if err == nil && len(notes) == 0 {
		t.Fatalf("%+v: no notes and no error", o)
	}
	checkMelody(t, notes)
	return notes, err
}

// A midiCase is a file, the part to play and what FromMIDI must give: the
// notes as [short] writes them, or "error: " and a part of the error.
type midiCase struct {
	name string
	file []byte
	o    MIDIOptions
	want string
}

// checkMIDICases checks each case in a subtest. It panics when FromMIDI
// does not return in 10 s.
func checkMIDICases(t *testing.T, cases []midiCase) {
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer time.AfterFunc(10*time.Second, func() { panic(tc.name + ": FromMIDI did not return in 10 s") }).Stop()
			notes, err := fromMIDI(t, tc.file, tc.o)
			got := short(notes)
			wantErr, isErr := strings.CutPrefix(tc.want, "error: ")
			if isErr && err != nil && strings.Contains(err.Error(), wantErr) {
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("FromMIDI = %s, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestFromMIDIEdgeCases(t *testing.T) {
	const ticksIn24h = 96 * 2 * 3600 * 24
	c4For := func(ticks uint32) string { return noteOn(0, 0, 60) + noteOff(ticks, 0, 60) + endOfTrack }
	twoChannels := smfFile(96, noteOn(0, 0, 60)+noteOff(96, 0, 60)+noteOn(0, 1, 72)+noteOff(96, 1, 72)+noteOn(0, 1, 74)+noteOff(96, 1, 74)+endOfTrack)
	checkMIDICases(t, []midiCase{
		{"auto picks the lead, the top note of a chord and a repeated note twice", testSMF(), anyPart, "79:250 72:250 74:250 R:250 76:500 76:250"},
		{"track 2 takes the notes of track 2 only", testSMF(), MIDIOptions{Track: 2, Channel: -1}, "48:500 43:500"},
		{"channel 1 takes the notes of channel 1 in all tracks", testSMF(), MIDIOptions{Track: -1, Channel: 1}, "48:500 43:500"},
		{"track 0 takes the notes of track 0 only", testSMF(), MIDIOptions{Track: 0, Channel: -1}, "error: no notes in MIDI track 0"},
		{"a track that the file does not have is an error", testSMF(), MIDIOptions{Track: 7, Channel: -1}, "error: no notes in MIDI track 7"},
		{"a file with no notes names no track in the error", smfFile(96, endOfTrack), anyPart, "error: track -1, channel -1"},
		{"channel 0 with any track takes the notes of channel 0, not the pick", twoChannels, MIDIOptions{Track: -1, Channel: 0}, "60:500"},
		{"the pick counts the notes of each channel of a track apart", twoChannels, anyPart, "72:500 74:500"},
		{"a note that ends at 24 h plays", smfFile(96, c4For(ticksIn24h), c4For(ticksIn24h)), anyPart, "60:86400000"},
		{"a note that ends 1 tick after 24 h is an error", smfFile(96, c4For(ticksIn24h+1), c4For(ticksIn24h+1)), anyPart, "error: 24 h"},
		{"a note that ends at its start tick is dropped, also at tick 0", smfFile(96, noteOn(0, 0, 60)+noteOff(0, 0, 60)+noteOn(96, 0, 62)+noteOff(96, 0, 62)+endOfTrack), anyPart, "62:500"},
		{"a grace note under 1 ms does not cut the note", smfFile(960, noteOn(0, 0, 72)+noteOn(1, 0, 79)+noteOff(1, 0, 79)+noteOff(958, 0, 72)+endOfTrack), anyPart, "72:500"},
		{"a file with all notes under 1 ms is an error", smfFile(9600, noteOn(0, 0, 72)+noteOff(1, 0, 72)+endOfTrack), anyPart, "error: shorter than 1 ms"},
		{"the same key that starts later on another channel strikes again", smfFile(480, noteOn(0, 0, 72)+noteOn(480, 1, 72)+noteOff(480, 0, 72)+noteOff(480, 1, 72)+endOfTrack), MIDIOptions{Track: 0, Channel: -1}, "72:500 72:1000"},
		{"a lower note that starts later does not sound", smfFile(480, noteOn(0, 0, 79)+noteOn(480, 1, 72)+noteOff(480, 1, 72)+noteOff(480, 0, 79)+endOfTrack), MIDIOptions{Track: 0, Channel: -1}, "79:1500"},
	})
}

// partNotes returns n notes of 100 ticks on channel ch, one after the
// other. Each note sounds all of keys, moved up 0 to 4 semitones in turn.
func partNotes(ch uint8, n int, keys ...uint8) string {
	var trk strings.Builder
	for i := range n {
		moved := slices.Clone(keys)
		for j := range moved {
			moved[j] += uint8(i % 5)
		}
		trk.WriteString(noteOn(0, ch, moved...) + noteOff(100, ch, moved...))
	}
	return trk.String()
}

func BenchmarkFromMIDI(b *testing.B) {
	tempos := ""
	for i := range 100 {
		tempos += tempoEvent(480, 100+i)
	}
	tracks := []string{tempos + endOfTrack}
	for ch := range uint8(10) {
		keys := []uint8{40 + 3*ch}
		if isChord := ch%2 == 1; isChord {
			keys = append(keys, 44+3*ch, 47+3*ch)
		}
		tracks = append(tracks, partNotes(ch, 300, keys...)+endOfTrack)
	}
	file := smfFile(480, tracks...)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := FromMIDI(bytes.NewReader(file), anyPart); err != nil {
			b.Fatal(err)
		}
	}
}

func TestFromMIDIPicksTheTune(t *testing.T) {
	// Step 1: Build the parts.
	tune, bass := partNotes(0, 40, 72), partNotes(2, 80, 36)
	pads, chords := partNotes(1, 60, 55, 59, 62), partNotes(1, 60, 40, 44, 47)
	vocal := trackName("Lead Vocal") + partNotes(3, 30, 60, 64, 67)
	half := partNotes(1, 30, 64)
	twoVoicesForHalf := noteOn(0, 1, 60) + half + noteOff(0, 1, 60) + half
	lineWith2Notes := func(togetherTicks uint32) string {
		return strings.Repeat(noteOn(0, 0, 72)+noteOff(50, 0, 72), 18) + noteOn(0, 0, 72, 73) + noteOff(togetherTicks, 0, 72, 73)
	}
	// Step 2: Compare the pick with the notes of the part to pick.
	track0, track1, track2 := MIDIOptions{Track: 0, Channel: -1}, MIDIOptions{Track: 1, Channel: -1}, MIDIOptions{Track: 2, Channel: -1}
	for _, tc := range []struct {
		name   string
		tracks []string
		want   MIDIOptions
	}{
		{"one note at a time above middle C beats busier chords and bass", []string{pads, bass, tune}, track2},
		{"a track named like a lead wins, also with chords", []string{pads, tune, vocal}, track2},
		{"the track name of a format 0 file is the title of the song, not the name of a part", []string{trackName("Leader of the Band") + pads + tune}, MIDIOptions{Track: -1, Channel: 0}},
		{"at equal note counts the lower track wins", []string{partNotes(0, 10, 72), partNotes(1, 10, 60)}, track0},
		{"61 notes with one voice for half the time are not a single line", []string{twoVoicesForHalf, tune}, track1},
		{"a named lead of 20 notes beats 60 chords", []string{chords, trackName("Melody") + partNotes(0, 20, 30)}, track1},
		{"a named lead of 19 notes does not beat 60 chords", []string{chords, trackName("Melody") + partNotes(0, 19, 30)}, track0},
		{"a line of 20 notes beats 60 chords", []string{chords, partNotes(0, 20, 72)}, track1},
		{"a line of 19 notes does not beat 60 chords", []string{chords, partNotes(0, 19, 72)}, track0},
		{"a line with one voice for 90% of its time beats 60 chords", []string{chords, lineWith2Notes(100)}, track1},
		{"a line with one voice for less than 90% of its time does not beat 60 chords", []string{chords, lineWith2Notes(101)}, track0},
		{"a line with a mean key of 60 beats 60 chords", []string{chords, strings.Repeat(noteOn(0, 0, 60)+noteOff(50, 0, 60), 20)}, track1},
		{"a line with a mean key of 59 does not beat 60 chords", []string{chords, partNotes(0, 20, 57)}, track0},
	} {
		for i := range tc.tracks {
			tc.tracks[i] += endOfTrack
		}
		file := smfFile(480, tc.tracks...)
		got, err := fromMIDI(t, file, anyPart)
		want, wantErr := fromMIDI(t, file, tc.want)
		if err != nil || wantErr != nil || !slices.Equal(got, want) {
			t.Errorf("%s: FromMIDI = %s, %v; want %s (docs/adr/0001)", tc.name, short(got[:min(3, len(got))]), err, short(want[:min(3, len(want))]))
		}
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

func TestFromMIDIManyHeldNotesAreFast(t *testing.T) {
	// Step 1: Build a file with all keys and a file with one key.
	const holders, ticks = 8000, 100000
	const longEnd = "\xff\x2f\x00"
	var allKeys []string
	for delay := uint32(0); delay < 160*128; delay += 128 {
		trk := noteOn(delay, 0, 0)
		for key := uint8(1); key < 128; key++ {
			trk += event(1, string([]byte{key, 100}))
		}
		allKeys = append(allKeys, trk+event(ticks-delay-127, longEnd))
	}
	oneKey := slices.Repeat([]string{noteOn(0, 0, 127) + event(ticks, longEnd)}, holders)
	tune := strings.Repeat(noteOn(1, 0, 60)+noteOff(1, 0, 60), ticks/2) + endOfTrack
	// Step 2: Check the time of each file.
	for _, tc := range []struct {
		name   string
		tracks []string
		limit  time.Duration
	}{
		{"20480 held notes: the skyline must not scan all held notes at each event", allKeys, 300 * time.Millisecond},
		{"8000 notes held at key 127 over 100000 ticks: the top note must not scan all held notes of its key at each tick", append(oneKey, tune), 2 * time.Second},
	} {
		file := smfFile(480, tc.tracks...)
		start := time.Now()
		notes, err := FromMIDI(bytes.NewReader(file), MIDIOptions{Track: -1, Channel: 0})
		if took := time.Since(start); err != nil || took > tc.limit {
			t.Errorf("%s: a %d KB file gives %d notes, %v, in %v; want under %v", tc.name, len(file)>>10, len(notes), err, took, tc.limit)
		}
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
	// Step 1: Add the test file, a cut copy and files with odd events.
	const c4OffRunning, c5OffRunning, g5OnRunning = "\x3c\x00", "\x48\x00", "\x4f\x64"
	c5, d5 := noteOn(0, 0, 72)+noteOff(10, 0, 72), noteOn(0, 0, 74)+noteOff(10, 0, 74)
	s := testSMF()
	f.Add(s)
	f.Add(s[:len(s)/2])
	f.Add(smfFile(96, endOfTrack))
	f.Add(smfFile(96, noteOn(0, 0, 60)+event(96, c4OffRunning)+"\x00\xff\x01\xff\xff\xff\x7f"))
	f.Add(smfFile(960, noteOn(0, 0, 72)+event(1, g5OnRunning)+noteOff(1, 0, 79)+event(958, c5OffRunning)+endOfTrack))
	f.Add(smfFile(960, c5+strings.Repeat("\xff\xff\xff\x7f\xff\x01\x01x", 17)+d5+endOfTrack))
	f.Add(smfFile(960, noteOn(0, 0, 72)+event(10, "\xff\x51\x00")+noteOff(10, 0, 72)+d5+endOfTrack))
	f.Add([]byte("MThd\x00\x00\x00\x06\x00\x0000\xe00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		// Step 2: Add a channel with any track and a track with any channel.
		opts := []MIDIOptions{anyPart}
		s, err := readSMF(b)
		if err == nil && len(s.spans) > 0 {
			sp := s.spans[len(b)%len(s.spans)]
			opts = append(opts, MIDIOptions{Track: -1, Channel: sp.ch}, MIDIOptions{Track: sp.track, Channel: -1})
		}
		// Step 3: Check the melody and the top notes of each selection.
		for _, o := range opts {
			fromMIDI(t, b, o)
			if err == nil {
				checkTopMatchesDelete(t, slices.DeleteFunc(slices.Clone(s.spans), func(sp span) bool {
					return o.Track >= 0 && sp.track != o.Track || o.Channel >= 0 && sp.ch != o.Channel || sp.offTick <= sp.onTick
				}))
			}
		}
	})
}

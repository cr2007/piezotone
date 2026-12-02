package piezotone

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"gitlab.com/gomidi/midi/v2/smf"
)

// drumChannel is General MIDI channel 10 (9 from 0). Its notes are drum
// sounds, not pitches, so the auto pick skips it.
const drumChannel = 9

// maxMIDIMS is the longest MIDI melody, 24 h.
const maxMIDIMS = 24 * 3600 * 1000

// MIDIOptions picks the notes to play. A value of -1 means "any". When both
// are -1, FromMIDI picks the track and channel of the tune (see pick).
type MIDIOptions struct {
	Track   int // 0 is the first track
	Channel int // 0 to 15
}

type span struct {
	track, ch, key int
	on, off        int64 // absolute ticks
}

// FromMIDI reads a standard MIDI file and returns one voice: when notes
// overlap, the highest note sounds.
func FromMIDI(r io.Reader, o MIDIOptions) ([]Note, error) {
	s, err := readSMF(r)
	if err != nil {
		return nil, fmt.Errorf("piezotone: read MIDI: %w", err)
	}
	if _, ok := s.TimeFormat.(smf.MetricTicks); !ok {
		return nil, errors.New("piezotone: MIDI files with SMPTE time are not supported")
	}
	var spans []span
	names := map[int]string{}
	for ti, tr := range s.Tracks {
		var abs int64
		open := map[[2]uint8]int{} // channel and key to the index in spans
		for _, ev := range tr {
			if abs += int64(ev.Delta); abs > math.MaxUint32 { // smf.TimeAt wraps here
				return nil, fmt.Errorf("piezotone: MIDI track %d is longer than 2^32 ticks", ti)
			}
			var ch, key, vel uint8
			var name string
			switch {
			case ev.Message.GetMetaTrackName(&name):
				names[ti] = name
			case ev.Message.GetNoteStart(&ch, &key, &vel):
				if i, ok := open[[2]uint8{ch, key}]; ok {
					spans[i].off = abs
				}
				open[[2]uint8{ch, key}] = len(spans)
				spans = append(spans, span{ti, int(ch), int(key), abs, -1})
			case ev.Message.GetNoteOff(&ch, &key, nil), ev.Message.GetNoteOn(&ch, &key, &vel): // the second is velocity 0
				if i, ok := open[[2]uint8{ch, key}]; ok {
					spans[i].off = abs
					delete(open, [2]uint8{ch, key})
				}
			}
		}
		for _, i := range open { // a note with no note off ends with its track
			spans[i].off = abs
		}
	}

	if o.Track < 0 && o.Channel < 0 {
		o.Track, o.Channel = pick(spans, names)
	}
	var sel []span
	for _, sp := range spans {
		if (o.Track < 0 || sp.track == o.Track) && (o.Channel < 0 || sp.ch == o.Channel) && sp.off > sp.on {
			sel = append(sel, sp)
		}
	}
	if len(sel) == 0 {
		return nil, fmt.Errorf("piezotone: no notes in MIDI track %d, channel %d (-1 is any)", o.Track, o.Channel)
	}

	// Skyline: between two event times, the highest held note sounds.
	var times []int64
	for _, sp := range sel {
		times = append(times, sp.on, sp.off)
	}
	slices.Sort(times)
	times = slices.Compact(times)
	at := make([]int, len(times)) // event times in ms
	for i, tick := range times {
		at[i] = int(math.Round(float64(s.TimeAt(tick)) / 1000))
		if at[i] < 0 || at[i] > maxMIDIMS || i > 0 && at[i] < at[i-1] { // for example a tempo event with no data
			return nil, errors.New("piezotone: the MIDI tempo events give times that are negative, go back or pass 24 h")
		}
	}
	var notes []step
	last := -2 // index in sel of the last note, -1 for a rest
	for i, t := range times[:len(times)-1] {
		top := -1
		for j, sp := range sel {
			if sp.on <= t && t < sp.off && (top < 0 || sp.key > sel[top].key || sp.key == sel[top].key && sp.on > sel[top].on) {
				top = j
			}
		}
		d := at[i+1] - at[i]
		if d == 0 { // shorter than the ms grid: drop it, so that the note around it stays one note
			continue
		}
		if top == last {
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
	if len(notes) == 0 {
		return nil, errors.New("piezotone: all MIDI notes are shorter than 1 ms")
	}
	return timed(notes), nil
}

// readSMF is smf.ReadFrom on the file from checkTracks. A panic in smf.ReadFrom
// (found by FuzzFromMIDI, for example on SMPTE time or a cut header) becomes an error.
func readSMF(r io.Reader) (s *smf.SMF, err error) {
	defer func() {
		if p := recover(); p != nil {
			s, err = nil, fmt.Errorf("bad file: %v", p)
		}
	}()
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return smf.ReadFrom(bytes.NewReader(checkTracks(b)))
}

// checkTracks reads the file the way smf.ReadFrom does: chunk by chunk, each event
// whole, also when it passes the end of its chunk. It cuts the file before a meta
// or sysex event that claims more bytes than the file has left. gomidi allocates
// the claimed length before it reads (4 GB for one Lakh MIDI file, 3.9 GB for a
// 31-byte file from FuzzFromMIDI), then reads the rest of the file into the event
// and stops; after the cut it reads the same notes. It also writes the status byte again in each channel event that uses running
// status after a meta or sysex event in its track. The SMF 1.0 spec says that
// these events cancel running status, but many files (for example karaoke files
// with lyric events) keep it, as most players do. gomidi drops such events, so
// their notes never end.
func checkTracks(b []byte) []byte {
	if len(b) < 14 || string(b[:4]) != "MThd" || binary.BigEndian.Uint32(b[4:]) != 6 {
		return b // smf.ReadFrom stops at the header
	}
	out := slices.Clone(b[:14])
	pos := 14
	var status byte // the running status of gomidi, which a meta or sysex event clears
	for pos+8 <= len(b) {
		head, n := b[pos:pos+8], int(binary.BigEndian.Uint32(b[pos+4:]))
		pos += 8
		if string(head[:4]) != "MTrk" { // gomidi skips other chunks
			end := min(pos+n, len(b))
			out, pos = append(append(out, head...), b[pos:end]...), end
			continue
		}
		trk, next, cut := walkTrack(b, pos, pos+n, &status)
		if cut {
			return append(binary.BigEndian.AppendUint32(append(out, "MTrk"...), uint32(len(trk))), trk...)
		}
		// The length grows by the status bytes written, and a chunk that the end of the file cuts
		// short gets the length of its data: gomidi fails when the file ends inside a chunk.
		out = binary.BigEndian.AppendUint32(append(out, "MTrk"...), uint32(min(n, len(b)-pos)+len(trk)-(next-pos)))
		out, pos = append(out, trk...), next
	}
	return append(out, b[pos:]...)
}

// walkTrack does checkTracks for the track chunk with data b[pos:end]. It returns
// the events read and the position after them, which can pass end. cut is true
// when it stopped before an event that claims more bytes than the file has left.
func walkTrack(b []byte, pos, end int, status *byte) (trk []byte, next int, cut bool) {
	vlq := func() (v uint32, ok bool) { // gomidi reads any number of bytes into a uint32
		for pos < len(b) {
			c := b[pos]
			pos++
			if v = v<<7 | uint32(c&0x7F); c < 0x80 {
				return v, true
			}
		}
		return 0, false
	}
	data := func(s byte) int { // program change (Cx) and channel pressure (Dx) have 1 data byte
		if s>>4 == 0xC || s>>4 == 0xD {
			return 1
		}
		return 2
	}
	var last byte // the last channel status in this track
	for pos < end {
		j := pos
		if _, ok := vlq(); !ok || pos == len(b) { // the delta time
			break
		}
		c := b[pos]
		pos++
		switch {
		case c == 0xFF || c == 0xF0 || c == 0xF7:
			*status = 0
			if c == 0xFF {
				pos++ // the meta type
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
			*status, last = c, c
			pos += data(c)
		case *status != 0: // running status: c is the first data byte
			pos += data(*status) - 1
		case last != 0: // running status after a meta or sysex event: write the status byte again
			trk = append(append(trk, b[j:pos-1]...), last)
			j, *status = pos-1, last
			pos += data(last) - 1
		default: // no status: gomidi skips c and the byte after it
			pos++
		}
		trk = append(trk, b[j:min(pos, len(b))]...)
	}
	return trk, min(pos, len(b)), false
}

// leadWords mark a track name of a tune, for example "Lead Vocal" or "MELODY".
var leadWords = []string{"vocal", "voice", "melody", "lead", "sing", "vox"}

// pick returns the track and channel of the tune. It takes the part with the
// most notes that passes the first rule that any part passes:
//  1. not drums, at least 20 notes, and a track name with a lead word;
//  2. not drums, at least 20 notes, one note at a time for at least 90% of its
//     sounding time, and a mean key of at least 60 (middle C);
//  3. not drums;
//  4. any part.
//
// The features follow Rizo et al., "A Pattern Recognition Approach for Melody
// Track Selection in MIDI Files", ISMIR 2006 (polyphony rate, mean pitch). On
// 1200 Lakh MIDI songs with a named lead, rule 2 alone finds it in 59%, and
// rule 3 (the old pick) in 3%. On the 909 POP909 songs (Wang et al., ISMIR 2020)
// with the track names removed, the pick plays the hand-made MELODY track in 94%.
func pick(spans []span, names map[int]string) (track, ch int) {
	parts := map[[2]int][]span{}
	for _, sp := range spans {
		parts[[2]int{sp.track, sp.ch}] = append(parts[[2]int{sp.track, sp.ch}], sp)
	}
	tune := func(k [2]int, s []span) bool { return k[1] != drumChannel && len(s) >= 20 }
	rules := []func(k [2]int, s []span) bool{
		func(k [2]int, s []span) bool {
			name := strings.ToLower(names[k[0]])
			return tune(k, s) && slices.ContainsFunc(leadWords, func(w string) bool { return strings.Contains(name, w) })
		},
		func(k [2]int, s []span) bool { return tune(k, s) && monophony(s) >= 0.9 && meanKey(s) >= 60 },
		func(k [2]int, _ []span) bool { return k[1] != drumChannel },
		func([2]int, []span) bool { return true },
	}
	for _, ok := range rules {
		best, n := [2]int{-1, -1}, 0
		for k, s := range parts {
			if c := len(s); ok(k, s) && (c > n || c == n && (k[0] < best[0] || k[0] == best[0] && k[1] < best[1])) {
				best, n = k, c
			}
		}
		if n > 0 {
			return best[0], best[1]
		}
	}
	return -1, -1
}

// monophony is the share of the sounding time of the notes in which one note sounds.
func monophony(s []span) float64 {
	type edge struct {
		at int64
		d  int
	}
	var ev []edge
	for _, sp := range s {
		if sp.off > sp.on {
			ev = append(ev, edge{sp.on, 1}, edge{sp.off, -1})
		}
	}
	slices.SortFunc(ev, func(a, b edge) int { return cmp.Or(cmp.Compare(a.at, b.at), a.d-b.d) }) // offs first
	var one, some int64
	n := 0
	for i, e := range ev {
		if i > 0 && n > 0 {
			some += e.at - ev[i-1].at
			if n == 1 {
				one += e.at - ev[i-1].at
			}
		}
		n += e.d
	}
	if some == 0 {
		return 0
	}
	return float64(one) / float64(some)
}

func meanKey(s []span) float64 {
	sum := 0
	for _, sp := range s {
		sum += sp.key
	}
	return float64(sum) / float64(len(s))
}

package piezotone

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"slices"
	"strings"
)

// drumChannel is General MIDI channel 10, counted from 0.
const drumChannel = 9

// maxMIDIMS is the latest event time that [FromMIDI] accepts: 24 h in ms.
const maxMIDIMS = 24 * 3600 * 1000

// MIDIOptions picks the notes to play. A value below 0 means "any". When
// both are below 0, FromMIDI picks the track and channel of the tune
// (docs/adr/0001). The zero value does not pick: it plays track 0,
// channel 0 only.
type MIDIOptions struct {
	Track   int // 0 is the first track
	Channel int // 0 to 15
}

// A span is one note of a MIDI file. An offTick of -1 means that no
// note off has ended it yet.
type span struct {
	track, ch, key  int
	onTick, offTick int64
}

// FromMIDI reads a standard MIDI file and returns one voice: when notes
// overlap, the highest note sounds (the skyline rule). o selects the
// track and channel; see [MIDIOptions]. docs/adr/0002 gives the rules of
// the MIDI reader.
func FromMIDI(r io.Reader, o MIDIOptions) ([]Note, error) {
	// Step 1: Read and parse the file.
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("piezotone: read MIDI: %w", err)
	}
	s, err := readSMF(b)
	if err != nil {
		return nil, fmt.Errorf("piezotone: read MIDI: %w", err)
	}
	if s.longTrack >= 0 {
		return nil, fmt.Errorf("piezotone: MIDI track %d is longer than 2^32 ticks", s.longTrack)
	}
	// Step 2: Select the notes of the track and channel.
	if o.Track < 0 && o.Channel < 0 {
		partNames := s.names
		if nameIsTheSongTitle := s.format == 0; nameIsTheSongTitle {
			partNames = nil
		}
		o.Track, o.Channel = pick(s.spans, partNames)
	}
	var sel []span
	for _, sp := range s.spans {
		inTrack := o.Track < 0 || sp.track == o.Track
		inChannel := o.Channel < 0 || sp.ch == o.Channel
		hasLength := sp.offTick > sp.onTick
		if inTrack && inChannel && hasLength {
			sel = append(sel, sp)
		}
	}
	if len(sel) == 0 {
		return nil, fmt.Errorf("piezotone: no notes in MIDI track %d, channel %d (-1 is any)", o.Track, o.Channel)
	}

	// Step 3: Give each start and end tick a time in whole ms.
	var times []int64
	for _, sp := range sel {
		times = append(times, sp.onTick, sp.offTick)
	}
	slices.Sort(times)
	times = slices.Compact(times)
	ms := make([]int, len(times))
	for i, tick := range times {
		ms[i] = int(math.Round(float64(s.timeAt(tick)) / 1000))
		outOfRange := ms[i] < 0 || ms[i] > maxMIDIMS
		goesBack := i > 0 && ms[i] < ms[i-1]
		if outOfRange || goesBack {
			return nil, errors.New("piezotone: the MIDI tempo events give times that are negative, go back or pass 24 h")
		}
	}
	// Step 4: Keep the highest note at each time.
	notes := skyline(sel, times, ms)
	if len(notes) == 0 {
		return nil, errors.New("piezotone: all MIDI notes are shorter than 1 ms")
	}
	return timed(notes), nil
}

// skyline returns the melody of sel: from each tick of times to the next,
// the highest sounding key, or a rest. ms gives the time of each tick.
// The same note or rest over several ticks gives one step, and a step of
// 0 ms is dropped. skyline sorts sel by start tick, and the notes with
// the same start tick from last to first, as [heldKeys.top] needs.
func skyline(sel []span, times []int64, ms []int) []step {
	// Step 1: Sort by start tick; equal starts go last to first.
	slices.SortStableFunc(sel, func(a, b span) int { return cmp.Compare(a.onTick, b.onTick) })
	for i, n := 0, 0; i < len(sel); i += n {
		n = 1
		for i+n < len(sel) && sel[i+n].onTick == sel[i].onTick {
			n++
		}
		slices.Reverse(sel[i : i+n])
	}
	var notes []step
	var held heldKeys
	next, last := 0, -1
	// Step 2: Walk the ticks in time order.
	for i, t := range times[:len(times)-1] {
		// Step 2.1: Hold the notes that start at this tick.
		for ; next < len(sel) && sel[next].onTick <= t; next++ {
			held.add(sel[next].key, int32(next))
		}
		// Step 2.2: Find the highest note; skip a step of 0 ms.
		top := held.top(sel, t)
		d := ms[i+1] - ms[i]
		if d == 0 {
			continue
		}
		// Step 2.3: Extend the last step, or add a note or a rest.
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

// heldKeys holds the notes that have started, as indexes into sel, by
// key. Bit k of any is set while byKey[k] may hold a note. The notes are
// added in the order of sel, so each byKey[k] is a stack with the note
// that wins at key k on top. Notes that ended stay in a stack until they
// come to its top.
type heldKeys struct {
	any   [2]uint64
	byKey [128][]int32
}

// add holds note j at key.
func (h *heldKeys) add(key int, j int32) {
	h.byKey[key] = append(h.byKey[key], j)
	h.any[key>>6] |= 1 << (key & 63)
}

// top returns the index in sel of the highest note that sounds at tick
// t, or -1 when no note sounds. At equal keys, the note that started
// last wins; at equal starts, the note that is last in sel. sel must be
// sorted by start tick, and t must not go back. top drops the notes that
// ended at or before t from the top of each stack only, so it drops each
// note once and does not scan the notes under the top.
func (h *heldKeys) top(sel []span, t int64) int {
	for w := len(h.any) - 1; w >= 0; w-- {
		for h.any[w] != 0 {
			key := w<<6 + bits.Len64(h.any[w]) - 1
			held := h.byKey[key]
			for len(held) > 0 && sel[held[len(held)-1]].offTick <= t {
				held = held[:len(held)-1]
			}
			h.byKey[key] = held
			if len(held) == 0 {
				h.any[w] &^= 1 << (key & 63)
				continue
			}
			return int(held[len(held)-1])
		}
	}
	return -1
}

// leadWords are the parts of a track name that mark a lead part.
var leadWords = []string{"vocal", "voice", "melody", "lead", "sing", "vox"}

// A part is the notes of one track and channel of a MIDI file.
type part struct {
	track, ch int
	notes     []span
}

// pick returns the track and channel of the tune by the first rule
// that a part meets: a lead name, a high single line, not drums, any part.
// The part with the most notes wins; at a tie, the lower track and
// channel. It returns -1, -1 when there are no notes. docs/adr/0001
// gives the rules.
func pick(spans []span, names map[int]string) (track, ch int) {
	// Step 1: Group the notes by track and channel, in that order.
	byPart := slices.Clone(spans)
	slices.SortFunc(byPart, func(a, b span) int { return cmp.Or(cmp.Compare(a.track, b.track), cmp.Compare(a.ch, b.ch)) })
	var parts []part
	for rest := byPart; len(rest) > 0; {
		first := rest[0]
		end := slices.IndexFunc(rest, func(sp span) bool { return sp.track != first.track || sp.ch != first.ch })
		if end < 0 {
			end = len(rest)
		}
		parts = append(parts, part{first.track, first.ch, rest[:end]})
		rest = rest[end:]
	}
	// Step 2: Define the rules, from strongest to weakest.
	notDrums := func(p part) bool { return p.ch != drumChannel }
	namedLead := func(p part) bool {
		name := strings.ToLower(names[p.track])
		hasLeadWord := slices.ContainsFunc(leadWords, func(w string) bool { return strings.Contains(name, w) })
		return notDrums(p) && len(p.notes) >= 20 && hasLeadWord
	}
	highSingleLine := func(p part) bool {
		return notDrums(p) && len(p.notes) >= 20 && monophony(p.notes) >= 0.9 && meanKey(p.notes) >= 60
	}
	anyPart := func(part) bool { return true }
	// Step 3: Return the largest part that meets the first rule met.
	for _, rule := range []func(part) bool{namedLead, highSingleLine, notDrums, anyPart} {
		var best part
		for _, p := range parts {
			if len(p.notes) > len(best.notes) && rule(p) {
				best = p
			}
		}
		if len(best.notes) > 0 {
			return best.track, best.ch
		}
	}
	return -1, -1
}

// monophony returns the share of the sounding time of s in which only one
// note sounds, from 0 to 1. It returns 0 when no note has a length.
func monophony(s []span) float64 {
	type edge struct {
		at     int64
		change int
	}
	// Step 1: List the start and end of each note in time order.
	edges := make([]edge, 0, 2*len(s))
	for _, sp := range s {
		edges = append(edges, edge{sp.onTick, 1}, edge{sp.offTick, -1})
	}
	slices.SortFunc(edges, func(a, b edge) int { return cmp.Compare(a.at, b.at) })
	// Step 2: Add up the time with one note and with any note.
	var single, sounding int64
	held := 0
	for i, e := range edges {
		if held > 0 {
			gap := e.at - edges[i-1].at
			sounding += gap
			if held == 1 {
				single += gap
			}
		}
		held += e.change
	}
	if sounding == 0 {
		return 0
	}
	return float64(single) / float64(sounding)
}

// meanKey returns the mean key of the notes in s.
func meanKey(s []span) float64 {
	sum := 0
	for _, sp := range s {
		sum += sp.key
	}
	return float64(sum) / float64(len(s))
}

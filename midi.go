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

const drumChannel = 9

const maxMIDIMS = 24 * 3600 * 1000

// MIDIOptions picks the notes to play. A value of -1 means "any". When both
// are -1, FromMIDI picks the track and channel of the tune (docs/adr/0001).
type MIDIOptions struct {
	Track   int // 0 is the first track
	Channel int // 0 to 15
}

type span struct {
	track, ch, key  int
	onTick, offTick int64
}

type noteKey struct{ ch, key uint8 }

// FromMIDI reads a standard MIDI file and returns one voice: when notes
// overlap, the highest note sounds (the skyline rule). docs/adr/0002 gives
// the rules of the MIDI reader.
func FromMIDI(r io.Reader, o MIDIOptions) ([]Note, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("piezotone: read MIDI: %w", err)
	}
	s, err := readSMF(b)
	if err != nil {
		return nil, fmt.Errorf("piezotone: read MIDI: %w", err)
	}
	if s.long >= 0 {
		return nil, fmt.Errorf("piezotone: MIDI track %d is longer than 2^32 ticks", s.long)
	}
	if o.Track < 0 && o.Channel < 0 {
		o.Track, o.Channel = pick(s.spans, s.names)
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
	notes := skyline(sel, times, ms)
	if len(notes) == 0 {
		return nil, errors.New("piezotone: all MIDI notes are shorter than 1 ms")
	}
	return timed(notes), nil
}

func skyline(sel []span, times []int64, ms []int) []step {
	slices.SortStableFunc(sel, func(a, b span) int { return cmp.Compare(a.onTick, b.onTick) })
	var notes []step
	var held heldKeys
	next, last := 0, -1
	for i, t := range times[:len(times)-1] {
		for ; next < len(sel) && sel[next].onTick <= t; next++ {
			held.add(sel[next].key, int32(next))
		}
		top := held.top(sel, t)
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

type heldKeys struct {
	any   [2]uint64
	byKey [128][]int32
}

func (h *heldKeys) add(key int, j int32) {
	h.byKey[key] = append(h.byKey[key], j)
	h.any[key>>6] |= 1 << (key & 63)
}

func (h *heldKeys) top(sel []span, t int64) int {
	for w := len(h.any) - 1; w >= 0; w-- {
		for h.any[w] != 0 {
			key := w<<6 + bits.Len64(h.any[w]) - 1
			held := slices.DeleteFunc(h.byKey[key], func(j int32) bool { return sel[j].offTick <= t })
			h.byKey[key] = held
			if len(held) == 0 {
				h.any[w] &^= 1 << (key & 63)
				continue
			}
			latest := len(held) - 1
			for latest > 0 && sel[held[latest-1]].onTick == sel[held[len(held)-1]].onTick {
				latest--
			}
			return int(held[latest])
		}
	}
	return -1
}

var leadWords = []string{"vocal", "voice", "melody", "lead", "sing", "vox"}

type part struct{ track, ch int }

func pick(spans []span, names map[int]string) (track, ch int) {
	byPart := slices.Clone(spans)
	slices.SortFunc(byPart, func(a, b span) int { return cmp.Or(cmp.Compare(a.track, b.track), cmp.Compare(a.ch, b.ch)) })
	notDrums := func(p part, _ []span) bool { return p.ch != drumChannel }
	namedLead := func(p part, s []span) bool {
		name := strings.ToLower(names[p.track])
		hasLeadWord := slices.ContainsFunc(leadWords, func(w string) bool { return strings.Contains(name, w) })
		return notDrums(p, s) && len(s) >= 20 && hasLeadWord
	}
	highSingleLine := func(p part, s []span) bool {
		return notDrums(p, s) && len(s) >= 20 && monophony(s) >= 0.9 && meanKey(s) >= 60
	}
	anyPart := func(part, []span) bool { return true }
	for _, rule := range []func(part, []span) bool{namedLead, highSingleLine, notDrums, anyPart} {
		best, n := part{-1, -1}, 0
		for rest := byPart; len(rest) > 0; {
			p := part{rest[0].track, rest[0].ch}
			end := len(rest)
			if i := slices.IndexFunc(rest, func(sp span) bool { return sp.track != p.track || sp.ch != p.ch }); i >= 0 {
				end = i
			}
			s := rest[:end]
			rest = rest[end:]
			if len(s) > n && rule(p, s) {
				best, n = p, len(s)
			}
		}
		if n > 0 {
			return best.track, best.ch
		}
	}
	return -1, -1
}

func monophony(s []span) float64 {
	type edge struct {
		at int64
		d  int
	}
	ev := make([]edge, 0, 2*len(s))
	for _, sp := range s {
		ev = append(ev, edge{sp.onTick, 1}, edge{sp.offTick, -1})
	}
	slices.SortFunc(ev, func(a, b edge) int { return cmp.Compare(a.at, b.at) })
	var one, some int64
	n := 0
	for i, e := range ev {
		if n > 0 {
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

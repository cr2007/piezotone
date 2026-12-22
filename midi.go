package piezotone

import (
	"cmp"
	"container/heap"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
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
		if inTrack && inChannel && sp.offTick > sp.onTick {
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
		if ms[i] < 0 || ms[i] > maxMIDIMS || i > 0 && ms[i] < ms[i-1] {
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
	held := &heldNotes{sel: sel}
	next, last := 0, -1
	for i, t := range times[:len(times)-1] {
		for ; next < len(sel) && sel[next].onTick <= t; next++ {
			heap.Push(held, next)
		}
		for held.Len() > 0 && sel[held.j[0]].offTick <= t {
			heap.Pop(held)
		}
		top := -1
		if held.Len() > 0 {
			top = held.j[0]
		}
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

type heldNotes struct {
	sel []span
	j   []int
}

func (h *heldNotes) Len() int      { return len(h.j) }
func (h *heldNotes) Swap(a, b int) { h.j[a], h.j[b] = h.j[b], h.j[a] }
func (h *heldNotes) Push(x any)    { h.j = append(h.j, x.(int)) }

func (h *heldNotes) Pop() any {
	x := h.j[len(h.j)-1]
	h.j = h.j[:len(h.j)-1]
	return x
}

func (h *heldNotes) Less(a, b int) bool {
	x, y := h.sel[h.j[a]], h.sel[h.j[b]]
	return cmp.Or(cmp.Compare(y.key, x.key), cmp.Compare(y.onTick, x.onTick), cmp.Compare(h.j[a], h.j[b])) < 0
}

type song struct {
	spans  []span
	names  map[int]string
	tempos tempos
	tpq    uint16
	long   int
}

type tempo struct {
	tick, us int64
	bpm      float64
}

type tempos []tempo

func (t tempos) Len() int           { return len(t) }
func (t tempos) Less(i, j int) bool { return t[i].tick < t[j].tick }
func (t tempos) Swap(i, j int)      { t[i], t[j] = t[j], t[i] }

func (t tempos) at(tick int64) int {
	return sort.Search(len(t), func(i int) bool { return t[i].tick > tick }) - 1
}

var errMIDIEnd = errors.New("the file ends inside a track chunk")

func readSMF(b []byte) (*song, error) {
	var h [14]byte
	copy(h[:], b)
	if len(b) < 13 || string(h[:4]) != "MThd" || binary.BigEndian.Uint32(h[4:]) != 6 {
		return nil, errors.New("no MThd chunk of 6 bytes")
	}
	if f := binary.BigEndian.Uint16(h[8:]); f > 2 {
		return nil, fmt.Errorf("SMF format %d", f)
	}
	div := binary.BigEndian.Uint16(h[12:])
	if div&0x8000 != 0 {
		return nil, errors.New("MIDI files with SMPTE time are not supported")
	}
	s := &song{names: map[int]string{}, tpq: cmp.Or(div, 960), long: -1}
	ntracks := int(binary.BigEndian.Uint16(h[10:]))
	var (
		pos        = min(14, len(b))
		end        = pos
		isTrack    bool
		trackCut   bool
		tr         int16 = -1
		status     byte
		trStatus   byte
		abs, trAbs int64
		closed     bool
		first      int
		open       [16][128]int32
	)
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
	stop := func() (*song, error) {
		if isTrack && pos < end {
			return nil, errMIDIEnd
		}
		s.endTrack(first, trAbs)
		return s.finish(), nil
	}
	for {
		if pos >= end {
			isTrack = false
			if pos == len(b) {
				return stop()
			}
			var h [8]byte
			pos += copy(h[:4], b[pos:])
			if pos == len(b) {
				return stop()
			}
			headerComplete := len(b)-pos >= 4
			trackCut = false
			pos += copy(h[4:], b[pos:])
			n := int(binary.BigEndian.Uint32(h[4:]))
			if string(h[:4]) != "MTrk" {
				if n > len(b)-pos {
					return stop()
				}
				pos += n
				end = pos
				continue
			}
			isTrack = true
			s.endTrack(first, trAbs)
			tr++
			trAbs, closed, first, open, trStatus = 0, false, len(s.spans), [16][128]int32{}, 0
			end = pos + n
			if headerComplete && n >= len(b)-pos {
				end, trackCut = len(b), true
			}
			continue
		}

		delta, ok := vlq()
		if !ok && !trackCut {
			return nil, errMIDIEnd
		}
		if !ok {
			isTrack = false
			return stop()
		}
		if pos == len(b) {
			return stop()
		}
		c := b[pos]
		pos++
		var st, d1, typ byte
		var n uint32
		var data []byte
		switch {
		case c == 0xFF || c == 0xF0 || c == 0xF7:
			status = 0
			if c == 0xFF {
				if pos == len(b) {
					return stop()
				}
				typ = b[pos]
				pos++
			}
			if n, ok = vlq(); !ok {
				return nil, errMIDIEnd
			}
			if claimsMoreThanTheFile := int64(n) > int64(len(b)-pos); claimsMoreThanTheFile {
				isTrack = false
				return stop()
			}
			if n > 0 && pos == len(b) {
				return stop()
			}
			data = b[pos : pos+min(int(n), len(b)-pos)]
			pos += len(data)
		case c >= 0x80 && c <= 0xEF:
			status, trStatus = c, c
			if pos == len(b) {
				return stop()
			}
			st, d1 = c, b[pos]
			pos++
		case status != 0:
			st, d1 = status, c
		case trStatus != 0:
			status, st, d1 = trStatus, trStatus, c
		default:
			pos = min(pos+1, len(b))
		}
		var d2 byte
		if kind := st >> 4; kind != 0 && kind != 0xC && kind != 0xD {
			if pos == len(b) {
				st = 0
			} else {
				d2 = b[pos]
				pos++
			}
		}

		if int(tr) > ntracks-1 {
			continue
		}
		if tr < 0 {
			return nil, errors.New("more than 32767 track chunks")
		}
		if c == 0xFF && typ == 0x2F {
			if !closed {
				closed = true
				trAbs += int64(delta)
				s.checkLength(int(tr), trAbs)
			}
			abs = 0
			continue
		}
		abs += int64(delta)
		if c == 0xFF && typ == 0x51 {
			s.tempos = append(s.tempos, tempo{tick: abs, bpm: tempoBPM(n, data)})
		}
		if closed {
			continue
		}
		trAbs += int64(delta)
		s.checkLength(int(tr), trAbs)
		ch, key := st&0x0F, d1&0x7F
		switch {
		case c == 0xFF && typ == 0x03:
			s.names[int(tr)] = string(data)
		case st>>4 == 0x9 && d2&0x7F > 0:
			if i := open[ch][key]; i > 0 {
				s.spans[i-1].offTick = trAbs
			}
			open[ch][key] = int32(len(s.spans) + 1)
			s.spans = append(s.spans, span{int(tr), int(ch), int(key), trAbs, -1})
		case st>>4 == 0x8 || st>>4 == 0x9:
			if i := open[ch][key]; i > 0 {
				s.spans[i-1].offTick = trAbs
				open[ch][key] = 0
			}
		}
	}
}

func (s *song) checkLength(track int, ticks int64) {
	if ticks > math.MaxUint32 && s.long < 0 {
		s.long = track
	}
}

func (s *song) endTrack(first int, ticks int64) {
	for i := first; i < len(s.spans); i++ {
		if s.spans[i].offTick < 0 {
			s.spans[i].offTick = ticks
		}
	}
}

func (s *song) finish() *song {
	sort.Sort(s.tempos)
	var lastTick, lastUS int64
	for i := range s.tempos {
		t := &s.tempos[i]
		if t.tick == lastTick {
			t.us = lastUS
			continue
		}
		us, bpm := int64(0), 120.0
		if p := s.tempos.at(t.tick - 1); p >= 0 {
			us, bpm = s.tempos[p].us, s.tempos[p].bpm
		}
		t.us = us + s.ticksUS(bpm, t.tick-lastTick)
		lastTick, lastUS = t.tick, t.us
	}
	return s
}

func (s *song) timeAt(tick int64) int64 {
	p := s.tempos.at(tick - 1)
	if p < 0 {
		return s.ticksUS(120, tick)
	}
	return s.tempos[p].us + s.ticksUS(s.tempos[p].bpm, tick-s.tempos[p].tick)
}

func (s *song) ticksUS(bpm float64, ticks int64) int64 {
	return time.Duration(int64(math.Round(60000000000 * float64(uint32(ticks)) / (bpm * float64(s.tpq))))).Microseconds()
}

func tempoBPM(n uint32, data []byte) float64 {
	if n == 0 {
		return 0
	}
	var q [5]byte
	i := len(q) - 1
	q[i] = byte(n & 0x7F)
	for x := n >> 7; x > 0; x >>= 7 {
		i--
		q[i] = byte(x&0x7F) | 0x80
	}
	var u [3]byte
	copy(u[copy(u[:], q[i+1:]):], data)
	return 6e7 / float64(uint32(u[0])<<16|uint32(u[1])<<8|uint32(u[2]))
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
		if sp.offTick > sp.onTick {
			ev = append(ev, edge{sp.onTick, 1}, edge{sp.offTick, -1})
		}
	}
	slices.SortFunc(ev, func(a, b edge) int { return cmp.Compare(a.at, b.at) })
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

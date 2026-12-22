package piezotone

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"
)

// A song is what [readSMF] reads from a file: the notes, the track names
// by track, the tempo map and the ticks per quarter note. long is the
// first track that reaches 2^32 ticks, or -1.
type song struct {
	spans  []span
	names  map[int]string
	tempos tempos
	tpq    uint16
	long   int
}

// A tempo is one tempo event: its tick, its time in microseconds, and the
// tempo from that tick on.
type tempo struct {
	tick, us int64
	bpm      float64
}

// tempos is the tempo map of a song, sorted by tick.
type tempos []tempo

// at returns the index of the last tempo event at or before tick, or -1
// when there is none.
func (t tempos) at(tick int64) int {
	return sort.Search(len(t), func(i int) bool { return t[i].tick > tick }) - 1
}

var errMIDIEnd = errors.New("the file ends inside a track chunk")

// readSMF reads the standard MIDI file b by the rules of gomidi v2.3.24
// smf.ReadFrom, with the repairs that docs/adr/0002 gives. It returns an
// error for a bad header or a file that ends inside a track chunk.
func readSMF(b []byte) (*song, error) {
	// Step 1: Check the header chunk.
	var h [14]byte
	copy(h[:], b)
	hasHeaderChunk := len(b) >= 13 && string(h[:4]) == "MThd" && binary.BigEndian.Uint32(h[4:]) == 6
	if !hasHeaderChunk {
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
	// Step 2: Set up the read state.
	var (
		pos        = min(14, len(b))
		end        = pos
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
		s.endTrack(first, trAbs)
		return s.finish(), nil
	}
	// Step 3: Read events until the file ends.
	for {
		// Step 3.1: At the end of a chunk, start the next chunk.
		if pos >= end {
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
			s.endTrack(first, trAbs)
			tr++
			trAbs, closed, first, open, trStatus = 0, false, len(s.spans), [16][128]int32{}, 0
			end = pos + n
			if headerComplete && n >= len(b)-pos {
				end, trackCut = len(b), true
			}
			continue
		}

		// Step 3.2: Read the delta time and the status byte.
		delta, ok := vlq()
		if !ok && !trackCut {
			return nil, errMIDIEnd
		}
		if !ok {
			return stop()
		}
		if pos == len(b) {
			return stop()
		}
		c := b[pos]
		pos++
		// Step 3.3: Read the data of the event.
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
				return stop()
			}
			data = b[pos : pos+int(n)]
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

		// Step 3.4: Skip the events of tracks past the header count.
		if int(tr) > ntracks-1 {
			continue
		}
		if tr < 0 {
			return nil, errors.New("more than 32767 track chunks")
		}
		// Step 3.5: Close the track at its end-of-track event.
		if c == 0xFF && typ == 0x2F {
			if !closed {
				closed = true
				trAbs += int64(delta)
				s.checkLength(int(tr), trAbs)
			}
			abs = 0
			continue
		}
		// Step 3.6: Add the delta time and keep tempo events.
		abs += int64(delta)
		if c == 0xFF && typ == 0x51 {
			s.tempos = append(s.tempos, tempo{tick: abs, bpm: tempoBPM(n, data)})
		}
		if closed {
			continue
		}
		trAbs += int64(delta)
		s.checkLength(int(tr), trAbs)
		// Step 3.7: Keep track names, note starts and note ends.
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

// checkLength sets s.long to track when ticks reaches 2^32 and no track
// did before.
func (s *song) checkLength(track int, ticks int64) {
	if ticks > math.MaxUint32 && s.long < 0 {
		s.long = track
	}
}

// endTrack ends at ticks each note from index first on that has no note
// off.
func (s *song) endTrack(first int, ticks int64) {
	for i := first; i < len(s.spans); i++ {
		if s.spans[i].offTick < 0 {
			s.spans[i].offTick = ticks
		}
	}
}

// finish sorts the tempo events by tick, gives each its time in
// microseconds and returns s. At equal ticks, the later event in the file
// wins.
func (s *song) finish() *song {
	slices.SortStableFunc(s.tempos, func(a, b tempo) int { return cmp.Compare(a.tick, b.tick) })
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

// timeAt returns the time of tick in microseconds by the tempo map. The
// tempo is 120 BPM before the first tempo event.
func (s *song) timeAt(tick int64) int64 {
	p := s.tempos.at(tick - 1)
	if p < 0 {
		return s.ticksUS(120, tick)
	}
	return s.tempos[p].us + s.ticksUS(s.tempos[p].bpm, tick-s.tempos[p].tick)
}

// ticksUS returns the length of ticks at bpm in microseconds. It wraps
// ticks to 32 bits and rounds as gomidi MetricTicks.Duration does.
func (s *song) ticksUS(bpm float64, ticks int64) int64 {
	return time.Duration(int64(math.Round(60000000000 * float64(uint32(ticks)) / (bpm * float64(s.tpq))))).Microseconds()
}

// tempoBPM returns the tempo in BPM of a tempo event with n data bytes.
// As gomidi does, it reads the 3 bytes after the first length byte, with
// zeros after short data. It returns 0 when n is 0.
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

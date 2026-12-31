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

	"github.com/cr2007/piezotone/internal/vlq"
)

// A song is what [readSMF] reads from a file: the notes, the track names
// by track, the tempo map and the ticks per quarter note. longTrack is the
// first track that reaches 2^32 ticks, or -1.
type song struct {
	spans     []span
	names     map[int]string
	tempos    tempos
	tpq       uint16
	longTrack int
	format    uint16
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

var errEndsInTrack = errors.New("the file ends inside a track chunk")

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
	format := binary.BigEndian.Uint16(h[8:])
	if format > 2 {
		return nil, fmt.Errorf("SMF format %d", format)
	}
	division := binary.BigEndian.Uint16(h[12:])
	if division&0x8000 != 0 {
		return nil, errors.New("MIDI files with SMPTE time are not supported")
	}
	s := &song{names: map[int]string{}, tpq: cmp.Or(division, 960), longTrack: -1, format: format}
	trackCount := int(binary.BigEndian.Uint16(h[10:]))
	// Step 2: Set up the read state.
	var (
		pos                  = min(14, len(b))
		chunkEnd             = pos
		track                = -1
		runningStatus        byte
		trackStatus          byte
		tempoTick, trackTick int64
		trackEnded           bool
		firstNote            int
		openNotes            [16][128]int32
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
		s.endTrack(firstNote, trackTick)
		s.timeTempos()
		return s, nil
	}
	// Step 3: Read events until the file ends.
	for {
		// Step 3.1: At the end of a chunk, start the next chunk.
		if pos >= chunkEnd {
			if pos == len(b) {
				return stop()
			}
			var head [8]byte
			pos += copy(head[:4], b[pos:])
			if pos == len(b) {
				return stop()
			}
			headerComplete := len(b)-pos >= 4
			pos += copy(head[4:], b[pos:])
			chunkLen, left := int64(binary.BigEndian.Uint32(head[4:])), int64(len(b)-pos)
			if string(head[:4]) != "MTrk" {
				if chunkLen > left {
					return stop()
				}
				pos += int(chunkLen)
				chunkEnd = pos
				continue
			}
			if lengthCutAfterData := !headerComplete && chunkLen > 0; lengthCutAfterData {
				return nil, errEndsInTrack
			}
			s.endTrack(firstNote, trackTick)
			track++
			trackTick, trackEnded, firstNote, openNotes, trackStatus = 0, false, len(s.spans), [16][128]int32{}, 0
			chunkEnd = len(b)
			if chunkLen < left {
				chunkEnd = pos + int(chunkLen)
			}
			continue
		}

		// Step 3.2: Read the delta time and the status byte.
		delta, ok := vlq()
		if !ok {
			return stop()
		}
		if pos == len(b) {
			return stop()
		}
		c := b[pos]
		pos++
		// Step 3.3: Read the data of the event.
		var channelStatus, d1, metaType byte
		var dataLen uint32
		var data []byte
		switch {
		case c == 0xFF || c == 0xF0 || c == 0xF7:
			runningStatus = 0
			if c == 0xFF {
				if pos == len(b) {
					return stop()
				}
				metaType = b[pos]
				pos++
			}
			if dataLen, ok = vlq(); !ok {
				return nil, errEndsInTrack
			}
			if claimsMoreThanTheFile := int64(dataLen) > int64(len(b)-pos); claimsMoreThanTheFile {
				return stop()
			}
			data = b[pos : pos+int(dataLen)]
			pos += len(data)
		case c >= 0x80 && c <= 0xEF:
			runningStatus, trackStatus = c, c
			if pos == len(b) {
				return stop()
			}
			channelStatus, d1 = c, b[pos]
			pos++
		case runningStatus != 0:
			channelStatus, d1 = runningStatus, c
		case trackStatus != 0:
			runningStatus, channelStatus, d1 = trackStatus, trackStatus, c
		default:
			pos = min(pos+1, len(b))
		}
		var d2 byte
		if kind := channelStatus >> 4; kind != 0 && kind != 0xC && kind != 0xD {
			if pos == len(b) {
				channelStatus = 0
			} else {
				d2 = b[pos]
				pos++
			}
		}

		// Step 3.4: Refuse tracks past int16; skip tracks past the header count.
		if track > math.MaxInt16 {
			return nil, errors.New("more than 32767 track chunks")
		}
		if track > trackCount-1 {
			continue
		}
		// Step 3.5: End the track at its end-of-track event.
		if c == 0xFF && metaType == 0x2F {
			if !trackEnded {
				trackEnded = true
				trackTick += int64(delta)
				s.checkLength(track, trackTick)
			}
			tempoTick = 0
			continue
		}
		// Step 3.6: Add the delta time and keep tempo events.
		tempoTick += int64(delta)
		if c == 0xFF && metaType == 0x51 {
			s.tempos = append(s.tempos, tempo{tick: tempoTick, bpm: tempoBPM(data)})
		}
		if trackEnded {
			continue
		}
		trackTick += int64(delta)
		s.checkLength(track, trackTick)
		// Step 3.7: Keep track names, note starts and note ends.
		ch, key := channelStatus&0x0F, d1&0x7F
		switch {
		case c == 0xFF && metaType == 0x03:
			s.names[track] = string(data)
		case channelStatus>>4 == 0x9 && d2&0x7F > 0:
			if i := openNotes[ch][key]; i > 0 {
				s.spans[i-1].offTick = trackTick
			}
			openNotes[ch][key] = int32(len(s.spans) + 1)
			s.spans = append(s.spans, span{track, int(ch), int(key), trackTick, -1})
		case channelStatus>>4 == 0x8 || channelStatus>>4 == 0x9:
			if i := openNotes[ch][key]; i > 0 {
				s.spans[i-1].offTick = trackTick
				openNotes[ch][key] = 0
			}
		}
	}
}

// checkLength sets s.longTrack to track when ticks reaches 2^32 and no
// track did before.
func (s *song) checkLength(track int, ticks int64) {
	if ticks > math.MaxUint32 && s.longTrack < 0 {
		s.longTrack = track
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

// timeTempos sorts the tempo events by tick and gives each its time in
// microseconds. At equal ticks, the later event in the file wins.
func (s *song) timeTempos() {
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
// ticks to 32 bits and rounds as gomidi MetricTicks.Duration does. A
// length of 2^63 ns or more, as at 0 BPM, is -2^63 ns on every platform,
// as gomidi gives on amd64: Go leaves that conversion to the platform.
func (s *song) ticksUS(bpm float64, ticks int64) int64 {
	ns := math.Round(60000000000 * float64(uint32(ticks)) / (bpm * float64(s.tpq)))
	if fitsInt64 := ns < 1<<63; !fitsInt64 {
		ns = math.MinInt64
	}
	return time.Duration(int64(ns)).Microseconds()
}

// tempoBPM returns the tempo in BPM of a tempo event with data. As gomidi
// does, it reads the 3 bytes after the first byte of the event length, with
// zeros after short data. It returns 0 when there is no data.
func tempoBPM(data []byte) float64 {
	if len(data) == 0 {
		return 0
	}
	event := vlq.Append(make([]byte, 0, 16), uint32(len(data)))
	event = append(event, data[:min(3, len(data))]...)
	event = append(event, 0, 0, 0)
	return 6e7 / float64(binary.BigEndian.Uint32(event)&0xFFFFFF)
}

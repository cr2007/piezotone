package piezotone

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"testing"

	"gitlab.com/gomidi/midi/v2"
	"gitlab.com/gomidi/midi/v2/smf"
)

func readWithGomidi(b []byte) (spans []span, names map[int]string, s *smf.SMF, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("bad file: %v", p)
		}
	}()
	if s, err = smf.ReadFrom(bytes.NewReader(checkTracks(b))); err != nil {
		return nil, nil, nil, err
	}
	if _, ok := s.TimeFormat.(smf.MetricTicks); !ok {
		return nil, nil, nil, errors.New("SMPTE time")
	}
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
	s := testSMF(&testing.T{})
	f.Add(s)
	f.Add(s[:len(s)/2])
	f.Add(s[:len(s)-1])
	var tr smf.Track
	tr.Add(0, smf.MetaTrackSequenceName("Lead"))
	tr.Add(0, smf.MetaTempo(90))
	tr.Add(0, midi.NoteOn(0, 72, 100))
	tr.Add(10, smf.Message{0xFF, 0x51, 0x01, 0x07})
	tr.Add(10, smf.MetaTempo(150))
	tr.Add(10, midi.NoteOn(0, 72, 0))
	tr.Add(0, midi.ProgramChange(0, 3))
	tr.Add(5, smf.Message{0xF0, 0x01, 0xF7})
	tr.Close(4)
	f.Add(encodeSMF(&testing.T{}, 0, tr, tr))
	f.Add([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk\x00\x00\x00\x0b\x00\x90\x3c\x64\x00\xff\x05\x01x\x60\x3c\x00"))
	f.Add([]byte("MThd\x00\x00\x00\x06\x00\x01\x00\x02\x00\x60XXXX\x00\x00\x00\x01\x00MTrk\x00\x00\x00\x04\x00\x90\x3c\x64MTrk\x00\x00\x00\x03\x60\x3c\x00MTrk\x01"))
	f.Fuzz(func(t *testing.T, b []byte) {
		spans, names, old, oldErr := readWithGomidi(b)
		s, err := readSMF(checkTracks(b))
		if err == nil && s.long >= 0 {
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
		for _, sp := range spans {
			for _, tick := range []int64{sp.onTick, sp.offTick} {
				if got, want := s.timeAt(tick), old.TimeAt(tick); got != want {
					t.Fatalf("time at tick %d: %d us, gomidi %d us", tick, got, want)
				}
			}
		}
	})
}

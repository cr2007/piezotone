package piezotone

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func checkMelody(t *testing.T, notes []Note) {
	t.Helper()
	var end int64
	for i, n := range notes {
		if n.Start.Nanoseconds() != end || n.Duration <= 0 || n.MIDI != Rest && (n.MIDI < 0 || n.MIDI > 127) {
			t.Fatalf("note %d is bad: %+v (previous note ends at %d ns)", i, n, end)
		}
		end += n.Duration.Nanoseconds()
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

func FuzzDecode(f *testing.F) {
	tone := make([]float32, 4410)
	for i := range tone {
		tone[i] = float32(math.Sin(2 * math.Pi * 440 * float64(i) / 44100))
	}
	f.Add(writeWAV(tone, 44100, 1, 16, waveFormatPCM, false))
	f.Add(writeWAV(tone, 8000, 2, 24, waveFormatPCM, true))
	f.Add(writeWAV(tone, 22050, 1, 32, waveFormatFloat, false))
	f.Add(encodeMP3(&testing.T{}, tone, 44100, 1))
	f.Add([]byte("fLaC"))
	f.Add([]byte("OggS"))
	f.Fuzz(func(t *testing.T, b []byte) {
		s, rate, err := Decode(b)
		if err != nil {
			return
		}
		if rate <= 0 {
			t.Fatalf("rate %d with no error", rate)
		}
		const maxSamplesForAFastRun = 1 << 13
		if len(s) > maxSamplesForAFastRun {
			return
		}
		notes, err := FromPCM(s, rate, PCMOptions{Drums: len(b)%2 == 0, MinNoteMS: int(b[len(b)-1]) % 70})
		if err == nil {
			checkMelody(t, notes)
		}
	})
}

func FuzzLameTag(f *testing.F) {
	const monoMPEG1TagOffset = 21
	tag := append(make([]byte, monoMPEG1TagOffset), "Info\x00\x00\x00\x0f"...)
	tag = append(append(tag, make([]byte, 112)...), "Lavc63.24\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x24\x04\xa4"...)
	f.Add(tag)
	f.Fuzz(func(t *testing.T, frame []byte) {
		if skip, pad, _ := lameTag(frame); skip < 0 || pad < 0 || skip > 4095+529 || pad > 4095 {
			t.Fatalf("skip %d, pad %d", skip, pad)
		}
	})
}

func sampleBytes(s []float32) []byte {
	b := make([]byte, 0, 4*len(s))
	for _, v := range s {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	return b
}

func withSample(s []float32, i int, v float64) []float32 {
	s[i] = float32(v)
	return s
}

func FuzzFromPCM(f *testing.F) {
	type opts struct {
		minHz, maxHz, voicing, silenceDB float64
		minNoteMS                        int
		drums                            bool
	}
	add := func(s []float32, rate int, o opts) {
		f.Add(sampleBytes(s), rate, o.minHz, o.maxHz, o.voicing, o.silenceDB, o.minNoteMS, o.drums)
	}
	a4 := synth([]tone{{69, 300}}, 44100, false)
	add(a4, 44100, opts{})
	add(nil, 44100, opts{})
	add(make([]float32, 100), math.MaxInt32, opts{})
	add(make([]float32, 100), 50, opts{minHz: 5, maxHz: 20})
	add(synth([]tone{{69 + 12*math.Log2(15000.0/440), 300}}, 44100, false), 44100, opts{maxHz: 20000})
	add(synth([]tone{{Rest, 4}, {69, 300}}, 44100, true), 44100, opts{minNoteMS: 10, drums: true})
	add(withSample(synth([]tone{{69, 300}}, 44100, false), 100, math.NaN()), 44100, opts{})
	add(synth([]tone{{69 + 12*math.Log2(4000.0/440), 300}}, 44100, false), 44100, opts{maxHz: 200})
	add(synth([]tone{{Rest, 200}, {69, 20}, {Rest, 200}}, 44100, false), 44100, opts{})
	f.Fuzz(func(t *testing.T, b []byte, rate int, minHz, maxHz, voicing, silenceDB float64, minNoteMS int, drums bool) {
		s := make([]float32, len(b)/4)
		for i := range s {
			s[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
		}
		const maxFramesForAFastRun = 2000
		if rate >= 100 && len(s)/(rate/100) > maxFramesForAFastRun {
			return
		}
		o := PCMOptions{MinHz: minHz, MaxHz: maxHz, Voicing: voicing, SilenceDB: silenceDB, MinNoteMS: minNoteMS, Drums: drums}
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		notes, err := FromPCM(s, rate, o)
		runtime.ReadMemStats(&m1)
		if alloc, budget := m1.TotalAlloc-m0.TotalAlloc, uint64(64<<20+4096*len(s)); alloc > budget {
			t.Fatalf("%d samples at %d Hz allocated %d MB, more than %d MB", len(s), rate, alloc>>20, budget>>20)
		}
		if err == nil {
			checkMelody(t, notes)
		}
		var nn *NoNotesError
		if errors.As(err, &nn) && slices.ContainsFunc([]float64{nn.Seconds, nn.PeakDB, nn.RMSDB, nn.BestContrast}, math.IsNaN) {
			t.Fatalf("NaN in %+v", nn)
		}
		if errors.As(err, &nn) && (nn.Voiced < 0 || nn.Voiced > nn.Frames) {
			t.Fatalf("%d of %d frames voiced", nn.Voiced, nn.Frames)
		}
		finite := slices.Clone(s)
		for i, v := range finite {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				finite[i] = 0
			}
		}
		if !slices.Equal(finite, s) {
			want, wantErr := FromPCM(finite, rate, o)
			if fmt.Sprint(notes, err) != fmt.Sprint(want, wantErr) {
				t.Fatalf("NaN or infinite samples give %v, %v; samples of 0 give %v, %v", notes, err, want, wantErr)
			}
		}
	})
}

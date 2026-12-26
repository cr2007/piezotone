package piezotone

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"testing"
)

// sampleBytes returns s as little-endian float32 bytes.
func sampleBytes(s []float32) []byte {
	b := make([]byte, 0, 4*len(s))
	for _, v := range s {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	return b
}

// withSample sets s[i] to v and returns s.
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

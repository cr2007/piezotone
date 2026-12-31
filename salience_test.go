package piezotone

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestHarmonicSalienceGivesNoNaNOnSpecialSpectra(t *testing.T) {
	const n, rate, lo = 16, 16000, 40
	pulses := func(at map[int]float32) []float32 {
		x := make([]float32, n)
		for i, v := range at {
			x[i] = v
		}
		return x
	}
	for _, c := range []struct {
		name      string
		frame     []float32
		wantPitch bool
	}{
		{"impulse: a flat spectrum has no peak", pulses(map[int]float32{0: 1}), false},
		{"a flat top of 3 bins is a peak", pulses(map[int]float32{0: 2, 4: 2, 6: 1}), true},
		{"pulse train: a bin of 0 next to each peak", pulses(map[int]float32{0: 1, n / 2: 1}), true},
		{"pulse train with peaks below the 1e-12 log floor", pulses(map[int]float32{0: 1e-13, n / 2: 1e-13}), true},
	} {
		mag, top := newMagFFT(ones(n), ones(n/2)).run(c.frame, 0)
		sal, odd := make([]float64, 128-lo), make([]float64, 128-lo)
		best, contrast := harmonicSalience(mag, top, sal, odd, lo, rate)
		if math.IsNaN(best) || math.IsNaN(contrast) || (best > 0) != c.wantPitch {
			t.Errorf("%s: spectrum %v, best %g, contrast %g; want a pitch: %t, and no NaN", c.name, mag, best, contrast, c.wantPitch)
		}
	}
}

func viterbiQuadratic(frames grid[float64]) []int {
	nc := frames.cols
	score := slices.Clone(frames.row(0))
	next := make([]float64, nc)
	bestPrev := make([]uint8, frames.rows*nc)
	for t := 1; t < frames.rows; t++ {
		row := frames.row(t)
		for c := range nc {
			best, arg := math.Inf(-1), 0
			for p := range nc {
				if s := score[p] - jumpCostPerSemitone*math.Abs(float64(c-p)); s > best {
					best, arg = s, p
				}
			}
			next[c], bestPrev[t*nc+c] = best+row[c], uint8(arg)
		}
		score, next = next, score
	}
	path := make([]int, frames.rows)
	path[len(path)-1] = slices.Index(score, slices.Max(score))
	for t := frames.rows - 1; t > 0; t-- {
		path[t-1] = int(bestPrev[t*nc+path[t]])
	}
	return path
}

func pathScore(g grid[float64], path []int) float64 {
	s := g.row(0)[path[0]]
	for i := 1; i < len(path); i++ {
		s += g.row(i)[path[i]] - jumpCostPerSemitone*math.Abs(float64(path[i]-path[i-1]))
	}
	return s
}

func TestViterbiFindsAPathAsGoodAsTheQuadraticSearch(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(17, 18))
	for trial := range 3000 {
		g := newGrid[float64](1+r.IntN(40), 1+r.IntN(80))
		levels := []int{3, 20, 1 << 20}[trial%3]
		for i := range g.v {
			g.v[i] = -float64(r.IntN(levels)) / 8
		}
		got, want := viterbi(g), viterbiQuadratic(g)
		if d := math.Abs(pathScore(g, got) - pathScore(g, want)); d > 1e-9 {
			t.Fatalf("trial %d: path score %g, the quadratic search %g", trial, pathScore(g, got), pathScore(g, want))
		}
		if noTies := levels == 1<<20; noTies && !slices.Equal(got, want) {
			t.Fatalf("trial %d, %d x %d grid with no ties: path %v, want %v", trial, g.rows, g.cols, got, want)
		}
	}
}

func TestParabolicPeakFindsTheVertex(t *testing.T) {
	for _, c := range []struct {
		name           string
		a, b, c        float64
		offset, logAmp float64
	}{
		{"the vertex of -(x-0.3)^2 is at 0.3 with height 0", -1.69, -0.09, -0.49, 0.3, 0},
		{"a flat top has its peak in the middle", 1, 1, 1, 0, 1},
	} {
		offset, logAmp := parabolicPeak(c.a, c.b, c.c)
		if !(math.Abs(offset-c.offset) <= 1e-12 && math.Abs(logAmp-c.logAmp) <= 1e-12) {
			t.Errorf("%s: parabolicPeak(%g, %g, %g) = %g, %g, want %g, %g", c.name, c.a, c.b, c.c, offset, logAmp, c.offset, c.logAmp)
		}
	}
}

func TestEqualLoudnessDependsOnlyOnTheBinFrequencyInHz(t *testing.T) {
	at44k := equalLoudness(441, 44100)
	for _, c := range []struct{ n, rate, bin1kHz int }{{16, 16000, 1}, {96, 48000, 2}, {441, 44100, 10}} {
		g := equalLoudness(c.n, c.rate)
		if math.Abs(g[c.bin1kHz]-at44k[10]) > 1e-12 {
			t.Errorf("%d Hz: gain at 1 kHz %g, want %g as at 44.1 kHz", c.rate, g[c.bin1kHz], at44k[10])
		}
	}
	at48k := equalLoudness(96, 48000)
	for j, v := range at48k[1:] {
		if hz := (j + 1) * 500; (hz >= 22050) != (v == 0) {
			t.Errorf("48 kHz: gain %g at %d Hz, want 0 from 22.05 kHz, the Nyquist frequency of the filter, and not 0 from 500 Hz to below it", v, hz)
		}
	}
}

func TestEqualLoudnessGivesTheResponseOfTheEssentiaFilter(t *testing.T) {
	want := map[int]float64{50: 0.047043408551, 150: 0.300545492531, 1000: 0.384291355525, 3000: 0.829769848979, 10000: 0.166140717761, 20000: 0.00266591668152}
	g := equalLoudness(882, 44100)
	if len(g) != 441 {
		t.Fatalf("%d gains for an FFT of 882 samples, want 441, one for each bin below the Nyquist frequency", len(g))
	}
	for hz, w := range want {
		if got := g[hz/50]; math.Abs(got-w) > 1e-9 {
			t.Errorf("gain %.12g at %d Hz, want %.12g, the scipy.signal.freqz response of the 44.1 kHz coefficients in Essentia src/algorithms/filters/equalloudness.cpp", got, hz, w)
		}
	}
	if g := equalLoudness(8, 88200); g[2] != 0 {
		t.Errorf("gain %g at exactly 22.05 kHz, want 0", g[2])
	}
}

func TestAddPartialAddsAnOddPartialToOddAsToSal(t *testing.T) {
	const lo, amp = 30, 2
	sal, odd := make([]float64, 40), make([]float64, 40)
	addPartial(sal, odd, lo, 60.5, amp)
	for _, k := range []int{60, 61} {
		if math.Abs(sal[k-lo]-amp/2) > 1e-12 || odd[k-lo] != sal[k-lo] {
			t.Errorf("MIDI %d, half a semitone from the fundamental: sal %g, odd %g; want %g in both", k, sal[k-lo], odd[k-lo], amp/2.0)
		}
	}
	if k := 48; sal[k-lo] == 0 || odd[k-lo] != 0 {
		t.Errorf("MIDI %d, an octave below: sal %g, odd %g; want sal above 0 and odd 0 for partial 2", k, sal[k-lo], odd[k-lo])
	}
}

func TestAddPartialAddsEveryPartialUpToPartials(t *testing.T) {
	const lo, pitch = 30, 70
	sal, odd := make([]float64, 41), make([]float64, 41)
	addPartial(sal, odd, lo, pitch, 1)
	for h := 1; h <= partials; h++ {
		if k := int(math.Round(pitch - partialSemitones[h-1])); sal[k-lo] == 0 {
			t.Errorf("partial %d of MIDI %d: sal 0 at MIDI %d, want above 0", h, pitch, k)
		}
	}
}

func addPartialWithACosinePerDistance(sal, odd []float64, lo int, pitch, amp float64) {
	w := 1.0
	for h := 1; h <= partials; h++ {
		f0 := pitch - partialSemitones[h-1]
		for k := int(math.Floor(f0)); k <= int(math.Ceil(f0)); k++ {
			inRange := k >= lo && k < lo+len(sal)
			if dist := math.Abs(f0 - float64(k)); inRange && dist < 1 {
				cw := math.Cos(math.Pi / 2 * dist)
				sal[k-lo] += w * cw * cw * amp
				if h%2 == 1 {
					odd[k-lo] += w * cw * cw * amp
				}
			}
		}
		w *= partialDecay
	}
}

func TestAddPartialGivesTheBitsOfACosinePerDistance(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 12))
	for range 200_000 {
		lo := 1 + rng.IntN(100)
		nc := 1 + rng.IntN(128-lo)
		sal, odd, wantSal, wantOdd := make([]float64, nc), make([]float64, nc), make([]float64, nc), make([]float64, nc)
		for range 1 + rng.IntN(3) {
			anywhere, amp := 170*rng.Float64()-20, rng.ExpFloat64()
			semitone := math.Round(anywhere)
			pitch := []float64{anywhere, semitone, math.Nextafter(semitone, anywhere), semitone + partialSemitones[rng.IntN(partials)]}[rng.IntN(4)]
			addPartial(sal, odd, lo, pitch, amp)
			addPartialWithACosinePerDistance(wantSal, wantOdd, lo, pitch, amp)
			if firstOtherBits(sal, wantSal) >= 0 || firstOtherBits(odd, wantOdd) >= 0 {
				t.Fatalf("lo %d, pitch %v, amp %v: sal %v, odd %v; want %v, %v", lo, pitch, amp, sal, odd, wantSal, wantOdd)
			}
		}
	}
}

func TestPartialSemitonesGivesTheBitsOfTheLog2Expression(t *testing.T) {
	for h := 1; h <= partials; h++ {
		if got, want := partialSemitones[h-1], 12*math.Log2(float64(h)); math.Float64bits(got) != math.Float64bits(want) {
			t.Errorf("partial %d: %v semitones above the fundamental, want %v, the bits of 12*math.Log2(%d)", h, got, want, h)
		}
	}
}

// leanViterbiVector is one line of testdata/lean-viterbi.jsonl, which
// `lean --run docs/lean/Piezotone.lean` writes from the Lean model of
// viterbi. The value of column c in row t is Values[t][c] * Scale in Go and
// Values[t][c] * Unit in the model, where a jump of one semitone costs K.
type leanViterbiVector struct {
	Scale          float64
	Unit, K, NC    int
	Values         [][]int
	Path           []int
	Score, Optimal int
}

// readLeanViterbiVectors returns the vectors in testdata/lean-viterbi.jsonl.
func readLeanViterbiVectors(t *testing.T) []leanViterbiVector {
	t.Helper()
	b, err := os.ReadFile("testdata/lean-viterbi.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var vs []leanViterbiVector
	for line := range strings.Lines(string(b)) {
		var v leanViterbiVector
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		vs = append(vs, v)
	}
	return vs
}

// TestViterbiMatchesTheLeanModel replays the vectors of the Lean model of
// viterbi (docs/adr/0007) on small grids. It checks the path and its exact
// score in model units. On a grid with more than one best path, the path
// checks the tie rule of the model.
func TestViterbiMatchesTheLeanModel(t *testing.T) {
	vs := readLeanViterbiVectors(t)
	ties := 0
	for _, v := range vs {
		if v.Optimal > 1 {
			ties++
		}
	}
	if len(vs) < 940 || ties == 0 {
		t.Fatalf("%d vectors, %d with a tie; want the full grid: run lean --run docs/lean/Piezotone.lean", len(vs), ties)
	}
	for _, v := range vs {
		if math.Abs(v.Scale*float64(v.K)-jumpCostPerSemitone*float64(v.Unit)) > 1e-12 {
			t.Fatalf("vector %+v: its units do not fit the jump cost %g of the code", v, jumpCostPerSemitone)
		}
		values := newGrid[float64](len(v.Values), v.NC)
		for t, row := range v.Values {
			for c := range row {
				values.row(t)[c] = float64(row[c]) * v.Scale
			}
		}
		got := viterbi(values)
		score := v.Unit * v.Values[0][got[0]]
		for t := 1; t < len(got); t++ {
			score += v.Unit*v.Values[t][got[t]] - v.K*max(got[t]-got[t-1], got[t-1]-got[t])
		}
		if !slices.Equal(got, v.Path) || score != v.Score {
			t.Errorf("vector %+v: path %v with score %d; the Lean model gives %v with score %d", v, got, score, v.Path, v.Score)
		}
	}
}

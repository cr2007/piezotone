package piezotone

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func TestHarmonicSalienceGivesNoNaNOnSpecialSpectra(t *testing.T) {
	const n, rate, lo = 16, 16000, 40
	pulses := func(at map[int]float64) []float64 {
		x := make([]float64, n)
		for i, v := range at {
			x[i] = v
		}
		return x
	}
	for _, c := range []struct {
		name      string
		frame     []float64
		wantPitch bool
	}{
		{"impulse: a flat spectrum has no peak", pulses(map[int]float64{0: 1}), false},
		{"a flat top of 3 bins is a peak", pulses(map[int]float64{0: 2, 4: 2, 6: 1}), true},
		{"pulse train: a bin of 0 next to each peak", pulses(map[int]float64{0: 1, n / 2: 1}), true},
		{"pulse train with peaks below the 1e-12 log floor", pulses(map[int]float64{0: 1e-13, n / 2: 1e-13}), true},
	} {
		mag, sal, odd := make([]float64, n/2), make([]float64, 128-lo), make([]float64, 128-lo)
		best, contrast := harmonicSalience(newMagFFT(n), slices.Repeat([]float64{1}, n/2), c.frame, mag, sal, odd, lo, rate)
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

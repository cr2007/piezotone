package piezotone

import (
	"math"
	"math/cmplx"
	"slices"
)

const (
	partials            = 8    // partials of a semitone that harmonic summation adds
	partialDecay        = 0.8  // weight of partial h+1 over the weight of partial h
	jumpCostPerSemitone = 0.15 // log salience that viterbi pays per semitone of change
)

// Coefficients of the ReplayGain equal-loudness filter at 44.1 kHz, as in
// Essentia EqualLoudness: a 10th-order Yule-Walk filter and a 2nd-order
// Butterworth high pass at 150 Hz.
var (
	yulewalkB    = []float64{0.05418656406430, -0.02911007808948, -0.00848709379851, -0.00851165645469, -0.00834990904936, 0.02245293253339, -0.02596338512915, 0.01624864962975, -0.00240879051584, 0.00674613682247, -0.00187763777362}
	yulewalkA    = []float64{1, -3.47845948550071, 6.36317777566148, -8.54751527471874, 9.47693607801280, -8.81498681370155, 6.85401540936998, -4.39470996079559, 2.19611684890774, -0.75104302451432, 0.13149317958808}
	butterworthB = []float64{0.98500175787242, -1.97000351574484, 0.98500175787242}
	butterworthA = []float64{1, -1.96977855582618, 0.97022847566350}
)

// equalLoudness returns the gain of the equal-loudness filter at each of
// the n/2 bins of an FFT of n samples at rate, as Melodia weights the
// spectrum before its salience (Salamon and Gomez 2012, III-A). The gain
// at a bin is the response of the 44.1 kHz filter at the bin frequency in
// Hz, so it does not depend on rate. It is 0 at 22.05 kHz and above,
// where the filter has no response.
func equalLoudness(n, rate int) []float64 {
	poly := func(c []float64, z complex128) complex128 {
		var sum complex128
		for _, v := range slices.Backward(c) {
			sum = sum*z + complex(v, 0)
		}
		return sum
	}
	gain := make([]float64, n/2)
	for j := range gain {
		hz := float64(j) * float64(rate) / float64(n)
		if hz >= 22050 {
			break
		}
		z := cmplx.Exp(complex(0, -2*math.Pi*hz/44100))
		gain[j] = cmplx.Abs(poly(yulewalkB, z) * poly(butterworthB, z) / (poly(yulewalkA, z) * poly(butterworthA, z)))
	}
	return gain
}

// harmonicSalience puts the salience of each semitone from lo into sal,
// from the peaks of the magnitudes mag of an FFT at rate, and the part of
// it that comes from odd partials into odd. The largest of mag is top. It
// returns the best salience and its ratio to the mean salience, or 0 and 0
// when no peak adds to sal.
func harmonicSalience(mag []float64, top float64, sal, odd []float64, lo, rate int) (best, contrast float64) {
	// Step 1: Add the partials of each peak within 40 dB of the top.
	clear(sal)
	clear(odd)
	within40dB := top / 100
	for j := 1; j < len(mag)-1; j++ {
		isPeak := mag[j] >= within40dB && mag[j] > mag[j-1] && mag[j] >= mag[j+1]
		if !isPeak {
			continue
		}
		offset, logAmp := parabolicPeak(math.Log(mag[j-1]+1e-12), math.Log(mag[j]+1e-12), math.Log(mag[j+1]+1e-12))
		pitch := midiOf((float64(j) + offset) * float64(rate) / float64(2*len(mag)))
		addPartial(sal, odd, lo, pitch, math.Exp(logAmp))
	}
	// Step 2: Find the best salience and its ratio to the mean.
	sum := 0.0
	for _, v := range sal {
		best, sum = max(best, v), sum+v
	}
	if best == 0 {
		return 0, 0
	}
	return best, best / (sum / float64(len(sal)))
}

// voicedRuns returns the start and the end (exclusive) of each run of
// frames with a contrast of voicing or more.
func voicedRuns(contrast []float64, voicing float64) [][2]int {
	var runs [][2]int
	for i := 0; i < len(contrast); i++ {
		j := i
		for j < len(contrast) && contrast[j] >= voicing {
			j++
		}
		if j > i {
			runs = append(runs, [2]int{i, j})
			i = j
		}
	}
	return runs
}

// logSalience replaces each value s of the salience row with the log
// salience log(s/best + 1e-6).
func logSalience(row []float64, best float64) {
	for c, s := range row {
		row[c] = math.Log(s/best + 1e-6)
	}
}

// viterbi returns the column of each row of values on the path with the
// largest sum of values, less jumpCostPerSemitone per column of change. It
// takes O(rows*cols) time: a sweep from each side finds the best previous
// column.
func viterbi(values grid[float64]) []int {
	// Step 1: Start from the values of the first row.
	nc := values.cols
	score, next := slices.Clone(values.row(0)), make([]float64, nc)
	below, left := make([]float64, nc), make([]int, nc)
	bestPrev := newGrid[uint8](values.rows, nc)
	// Step 2: For each later row, find the best previous column of each column.
	for t := 1; t < values.rows; t++ {
		// Step 2.1: Sweep up for the best previous column at or below c.
		p := 0
		for c, stay := range score {
			below[c] = score[p] - jumpCostPerSemitone*float64(c-p)
			if below[c] < stay {
				below[c], p = stay, c
			}
			left[c] = p
		}
		// Step 2.2: Sweep down for a better previous column at or above c.
		row, prev := values.row(t), bestPrev.row(t)
		p = nc - 1
		for c := nc - 1; c >= 0; c-- {
			above := score[p] - jumpCostPerSemitone*float64(p-c)
			if above <= score[c] {
				above, p = score[c], c
			}
			best, arg := below[c], left[c]
			if above > best {
				best, arg = above, p
			}
			next[c], prev[c] = best+row[c], uint8(arg)
		}
		score, next = next, score
	}
	// Step 3: Follow the back pointers from the best last column.
	path := make([]int, values.rows)
	path[len(path)-1] = slices.Index(score, slices.Max(score))
	for t := values.rows - 1; t > 0; t-- {
		path[t-1] = int(bestPrev.row(t)[path[t]])
	}
	return path
}

// parabolicPeak fits a parabola through the points (-1, a), (0, b) and
// (1, c), and returns the offset and the height of its vertex. When the
// parabola opens up or is flat, it returns 0 and b.
func parabolicPeak(a, b, c float64) (offset, logAmp float64) {
	if den := a - 2*b + c; den < 0 {
		offset = 0.5 * (a - c) / den
	}
	return offset, b - 0.25*(a-c)*offset
}

// partialSemitones holds 12*log2(h) for partial h from 1 to partials: the
// semitones from a fundamental up to its partial h. partialWeights holds
// partialDecay^(h-1), its weight in the salience.
var partialSemitones, partialWeights = func() (semitones, weights [partials]float64) {
	w := 1.0
	for h := range partials {
		semitones[h], weights[h] = 12*math.Log2(float64(h+1)), w
		w *= partialDecay
	}
	return semitones, weights
}()

// addPartial adds a partial at pitch (in MIDI, with a fraction) and of
// amplitude amp to the salience in sal of each semitone from lo that it
// can be partial h of, for h from 1 to partials. It adds
// amp * partialDecay^(h-1) * cos^2(pi/2 * d) for a distance d below 1.
// It adds the same amount to odd when h is odd. Fundamentals an octave
// apart are at the same distance d, so they share its cosine.
func addPartial(sal, odd []float64, lo int, pitch, amp float64) {
	taper := func(dist float64) float64 {
		if dist < 1 {
			return math.Cos(math.Pi / 2 * dist)
		}
		return 0
	}
	for first := 1; first <= partials; first += 2 {
		frac, below, above := -1.0, 0.0, 0.0
		for h := first; h <= partials; h *= 2 {
			f0, w := pitch-partialSemitones[h-1], partialWeights[h-1]
			floor := math.Floor(f0)
			k := int(floor) - lo
			if inRange := k >= -1 && k < len(sal); !inRange {
				continue
			}
			if d := f0 - floor; d != frac {
				frac, below, above = d, taper(d), taper(floor+1-f0)
			}
			for i, cw := range [2]float64{below, above} {
				if k+i < 0 || k+i >= len(sal) {
					continue
				}
				sal[k+i] += w * cw * cw * amp
				if h == first {
					odd[k+i] += w * cw * cw * amp
				}
			}
		}
	}
}

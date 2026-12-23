package piezotone

import (
	"math"
	"slices"
)

const (
	partials            = 8
	partialDecay        = 0.8
	jumpCostPerSemitone = 0.15
)

// harmonicSalience puts the salience of each semitone from lo into sal,
// from the spectral peaks of frame, and the part of it that comes from odd
// partials into odd. It returns the best salience and its ratio to the
// mean salience, or 0 and 0 when no peak adds to sal. mag is a work buffer.
func harmonicSalience(spec magFFT, frame, mag, sal, odd []float64, lo, rate int) (best, contrast float64) {
	top := spec.run(frame, mag)
	clear(sal)
	clear(odd)
	for j := 1; j < len(mag)-1; j++ {
		isPeak := mag[j] > mag[j-1] && mag[j] >= mag[j+1]
		within40dB := mag[j] >= top/100
		if !isPeak || !within40dB {
			continue
		}
		offset, logAmp := parabolicPeak(math.Log(mag[j-1]+1e-12), math.Log(mag[j]+1e-12), math.Log(mag[j+1]+1e-12))
		pitch := midiOf((float64(j) + offset) * float64(rate) / float64(len(frame)))
		addPartial(sal, odd, lo, pitch, math.Exp(logAmp))
	}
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
// true values in voiced.
func voicedRuns(voiced []bool) [][2]int {
	var runs [][2]int
	for i := 0; i < len(voiced); i++ {
		if !voiced[i] {
			continue
		}
		j := i
		for j < len(voiced) && voiced[j] {
			j++
		}
		runs = append(runs, [2]int{i, j})
		i = j
	}
	return runs
}

// viterbi returns the column of each row of frames on the path with the
// largest sum of values, less jumpCostPerSemitone per column of change.
// It takes O(rows*cols) time: a sweep from each side finds the best
// previous column.
func viterbi(frames grid[float64]) []int {
	// Step 1: Start from the values of the first row.
	nc := frames.cols
	score := slices.Clone(frames.row(0))
	next := make([]float64, nc)
	left, right := make([]int, nc), make([]int, nc)
	bestPrev := make([]uint8, frames.rows*nc)
	jump := func(c, p int) float64 { return score[p] - jumpCostPerSemitone*math.Abs(float64(c-p)) }
	// Step 2: For each later row, find the best previous column of each column.
	for t := 1; t < frames.rows; t++ {
		row := frames.row(t)
		// Step 2.1: Sweep up for the best previous column at or below c.
		for c := range nc {
			left[c] = c
			if c > 0 && jump(c, left[c-1]) >= jump(c, c) {
				left[c] = left[c-1]
			}
		}
		// Step 2.2: Sweep down for the best previous column at or above c.
		for c := nc - 1; c >= 0; c-- {
			right[c] = c
			if c < nc-1 && jump(c, right[c+1]) > jump(c, c) {
				right[c] = right[c+1]
			}
		}
		// Step 2.3: Keep the better side and its back pointer.
		for c := range nc {
			arg := left[c]
			if jump(c, right[c]) > jump(c, arg) {
				arg = right[c]
			}
			next[c], bestPrev[t*nc+c] = jump(c, arg)+row[c], uint8(arg)
		}
		score, next = next, score
	}
	// Step 3: Follow the back pointers from the best last column.
	path := make([]int, frames.rows)
	path[len(path)-1] = slices.Index(score, slices.Max(score))
	for t := frames.rows - 1; t > 0; t-- {
		path[t-1] = int(bestPrev[t*nc+path[t]])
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

// addPartial adds a partial at pitch (in MIDI, with a fraction) and of
// amplitude amp to the salience in sal of each semitone from lo that it
// can be partial h of, for h from 1 to partials. It adds
// amp * partialDecay^(h-1) * cos^2(pi/2 * d) for a distance d below 1.
// It adds the same amount to odd when h is odd.
func addPartial(sal, odd []float64, lo int, pitch, amp float64) {
	w := 1.0
	for h := 1; h <= partials; h++ {
		f0 := pitch - 12*math.Log2(float64(h))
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

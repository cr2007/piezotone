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

func harmonicSalience(spec magFFT, frame, mag, sal []float64, lo, rate int) (best, contrast float64) {
	top := spec.run(frame, mag)
	clear(sal)
	for j := 1; j < len(mag)-1; j++ {
		isPeak := mag[j] > mag[j-1] && mag[j] >= mag[j+1]
		within40dB := mag[j] >= top/100
		if !isPeak || !within40dB {
			continue
		}
		offset, logAmp := parabolicPeak(math.Log(mag[j-1]+1e-12), math.Log(mag[j]+1e-12), math.Log(mag[j+1]+1e-12))
		pitch := midiOf((float64(j) + offset) * float64(rate) / float64(len(frame)))
		addPartial(sal, lo, pitch, math.Exp(logAmp))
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

func viterbi(frames grid[float64]) []int {
	nc := frames.cols
	score := slices.Clone(frames.row(0))
	next := make([]float64, nc)
	left, right := make([]int, nc), make([]int, nc)
	bestPrev := make([]uint8, frames.rows*nc)
	jump := func(c, p int) float64 { return score[p] - jumpCostPerSemitone*math.Abs(float64(c-p)) }
	for t := 1; t < frames.rows; t++ {
		row := frames.row(t)
		for c := range nc {
			left[c] = c
			if c > 0 && jump(c, left[c-1]) >= jump(c, c) {
				left[c] = left[c-1]
			}
		}
		for c := nc - 1; c >= 0; c-- {
			right[c] = c
			if c < nc-1 && jump(c, right[c+1]) > jump(c, c) {
				right[c] = right[c+1]
			}
		}
		for c := range nc {
			arg := left[c]
			if jump(c, right[c]) > jump(c, arg) {
				arg = right[c]
			}
			next[c], bestPrev[t*nc+c] = jump(c, arg)+row[c], uint8(arg)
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

func parabolicPeak(a, b, c float64) (offset, logAmp float64) {
	if den := a - 2*b + c; den < 0 {
		offset = 0.5 * (a - c) / den
	}
	return offset, b - 0.25*(a-c)*offset
}

func addPartial(sal []float64, lo int, pitch, amp float64) {
	w := 1.0
	for h := 1; h <= partials; h++ {
		f0 := pitch - 12*math.Log2(float64(h))
		for k := int(math.Floor(f0)); k <= int(math.Ceil(f0)); k++ {
			inRange := k >= lo && k < lo+len(sal)
			if dist := math.Abs(f0 - float64(k)); inRange && dist < 1 {
				cw := math.Cos(math.Pi / 2 * dist)
				sal[k-lo] += w * cw * cw * amp
			}
		}
		w *= partialDecay
	}
}

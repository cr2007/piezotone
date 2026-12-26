package piezotone

import (
	"math"
	"runtime"
	"slices"
	"sync"
)

// TickMIDI is the pitch of a drum tick in a rest (C7).
const TickMIDI = 96

const (
	drumStrikeGapMS = 25 // rest before a held note that a hit strikes again
	drumTickMS      = 15 // length of a tick on a hit in a rest
)

// drumOnsets marks the drum hits in the short log spectrum L: the peaks of
// the flux of its percussive part, picked as librosa.onset.onset_detect
// picks them.
func drumOnsets(L grid[float32]) []bool {
	// Step 1: Find the percussive flux.
	n := L.rows
	env := percussiveFlux(L)
	// Step 2: Pick the peaks of the flux by the rules of librosa.
	hi := slices.Max(env)
	pk := make([]bool, n)
	if hi == 0 {
		return pk
	}
	const preMaxFrames, avgFrames, delta, waitFrames = 3, 10, 0.07, 3
	last := -waitFrames - 1
	for t := range n {
		e := env[t] / hi
		m, c, isLocalMax := 0.0, 0, true
		for j := max(0, t-avgFrames); j <= min(n-1, t+avgFrames); j++ {
			m += env[j] / hi
			c++
			if j >= t-preMaxFrames && j <= t && env[j] > env[t] {
				isLocalMax = false
			}
		}
		aboveMean := e >= m/float64(c)+delta
		waited := t-last > waitFrames
		if isLocalMax && aboveMean && waited {
			pk[t], last = true, t
		}
	}
	return pk
}

// percussiveFlux returns the rise of the percussive part of L over the
// frame before, for each frame. It masks each bin softly by the medians of
// expm1(L) over time and over bins. The medians select values, and
// [math.Expm1] is monotone on float32 inputs, so it calls Expm1 once per
// cell. It splits the frames into one band per GOMAXPROCS.
func percussiveFlux(L grid[float32]) []float64 {
	n, nb := L.rows, L.cols
	const medianHalf, margin, ringRows = 8, 3, 2*8 + 2
	env := make([]float64, n)
	band := func(from, to int) {
		// Step 1: Fill a ring of expm1(L) rows, from the frames before the band.
		lo, hi := max(0, from-1-medianHalf), min(n, to+medianHalf)
		ring := make([]float64, ringRows*nb)
		fill := func(t int) {
			for k, v := range L.row(t) {
				ring[(t-lo)%ringRows*nb+k] = math.Expm1(float64(v))
			}
		}
		for t := lo; t < min(lo+medianHalf+1, hi); t++ {
			fill(t)
		}
		percussivePart, cur, prev := make([]float64, nb), make([]float64, nb), make([]float64, nb)
		keepPercussive := func(k int, m []float64) { percussivePart[k] = m[0] }
		slideMedian(ring, nb, hi-lo, medianHalf, func(i int, harmonicPart []float64) {
			// Step 2: Fill the row that the next slide reads.
			t := lo + i
			if t+medianHalf+1 < hi {
				fill(t + medianHalf + 1)
			}
			if t < from-1 || t >= to {
				return
			}
			// Step 3: Mask each bin softly and add its rise to the flux.
			e := ring[i%ringRows*nb:][:nb]
			slideMedian(e, 1, nb, medianHalf, keepPercussive)
			for k := range nb {
				h, p := harmonicPart[k], percussivePart[k]
				m := 0.0
				if p+h > 0 {
					m = p * p / (p*p + margin*margin*h*h)
				}
				cur[k] = math.Log1p(e[k] * m)
				if t >= from && t > 0 {
					env[t] += math.Max(0, cur[k]-prev[k])
				}
			}
			cur, prev = prev, cur
		})
	}
	// Step 4: Run one band of frames per goroutine.
	var wg sync.WaitGroup
	bands := min(runtime.GOMAXPROCS(0), n)
	for b := range bands {
		wg.Go(func() { band(b*n/bands, (b+1)*n/bands) })
	}
	wg.Wait()
	return env
}

// addDrums puts the drum hits into steps. A hit inside a held note,
// more than 80 ms after its start and 60 ms before its end, strikes the
// note again after drumStrikeGapMS of rest. A hit in a rest becomes a
// tick of drumTickMS at [TickMIDI].
func addDrums(steps []step, hits []bool) []step {
	var out []step
	t := 0
	for _, s := range steps {
		// Step 1: Cut the step at each hit inside it.
		cur := t
		for i := (t + hopMS - 1) / hopMS; i < len(hits) && i*hopMS < t+s.ms; i++ {
			at := i * hopMS
			if !hits[i] {
				continue
			}
			// Step 1.1: Strike a held note again after a short rest.
			const strikeAfterStartMS, strikeBeforeEndMS = 80, 60
			insideHeldNote := s.midi != Rest && at > t+strikeAfterStartMS && at < t+s.ms-strikeBeforeEndMS
			if insideHeldNote && at-drumStrikeGapMS > cur {
				out = append(out, step{s.midi, at - drumStrikeGapMS - cur}, step{Rest, drumStrikeGapMS})
				cur = at
			}
			// Step 1.2: Put a tick on a hit in a rest.
			insideRest := s.midi == Rest && at >= cur && at+drumTickMS < t+s.ms
			if insideRest {
				if at > cur {
					out = append(out, step{Rest, at - cur})
				}
				out = append(out, step{TickMIDI, drumTickMS})
				cur = at + drumTickMS
			}
		}
		// Step 2: Keep the part of the step after the last cut.
		if t+s.ms > cur {
			out = append(out, step{s.midi, t + s.ms - cur})
		}
		t += s.ms
	}
	return out
}

// slideMedian calls each for each of the count rows of src, a matrix of
// cols columns. It gives the median of each column over the 2*half+1 rows
// around row i; the window is shorter at the ends. each must not keep row.
// src holds row r at r mod len(src)/cols, so it can be a ring of 2*half+2
// rows in which each(i) fills row i+half+1.
func slideMedian[T float32 | float64](src []T, cols, count, half int, each func(i int, row []float64)) {
	// Step 1: Fill a sorted window per column with the first half rows.
	w := 2*half + 1
	buf := make([]float64, cols*w+cols)
	wins, row := buf[:cols*w], buf[cols*w:]
	size, rows := 0, len(src)/max(cols, 1)
	for j := range min(half, count) {
		for c := range cols {
			insertSorted(wins[c*w:c*w+size+1], float64(src[j*cols+c]))
		}
		size++
	}
	// Step 2: For each row, slide the windows and give their medians.
	for i := range count {
		in, out := i+half < count, i-half-1 >= 0
		newRow, oldRow := src[min(i+half, count-1)%rows*cols:][:cols], src[max(i-half-1, 0)%rows*cols:][:cols]
		switch {
		case in && out:
			for c := range cols {
				replaceSorted(wins[c*w:c*w+size], float64(oldRow[c]), float64(newRow[c]))
			}
		case in:
			for c := range cols {
				insertSorted(wins[c*w:c*w+size+1], float64(newRow[c]))
			}
			size++
		case out:
			for c := range cols {
				removeSorted(wins[c*w:c*w+size], float64(oldRow[c]))
			}
			size--
		}
		for c := range cols {
			row[c] = wins[c*w+size/2]
		}
		each(i, row)
	}
}

// insertSorted inserts v into the sorted s[:len(s)-1] so that s stays
// sorted. The last element of s is free space.
func insertSorted(s []float64, v float64) {
	k, _ := slices.BinarySearch(s[:len(s)-1], v)
	copy(s[k+1:], s[k:len(s)-1])
	s[k] = v
}

// removeSorted removes one copy of old from the sorted s. The last
// element of s is then not in use.
func removeSorted(s []float64, old float64) {
	k, _ := slices.BinarySearch(s, old)
	copy(s[k:], s[k+1:])
}

// replaceSorted replaces one copy of old in the sorted s with v so that
// s stays sorted.
func replaceSorted(s []float64, old, v float64) {
	k, _ := slices.BinarySearch(s, old)
	for k > 0 && s[k-1] > v {
		s[k] = s[k-1]
		k--
	}
	for k+1 < len(s) && s[k+1] < v {
		s[k] = s[k+1]
		k++
	}
	s[k] = v
}

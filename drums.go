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
	const preMaxFrames, avgFrames, delta, waitFrames = 3, 10, 0.07, 3
	last := -waitFrames - 1
	for t, e := range env {
		around, sum := env[max(0, t-avgFrames):min(n, t+avgFrames+1)], 0.0
		for _, v := range around {
			sum += v / hi
		}
		isLocalMax := e == slices.Max(env[max(0, t-preMaxFrames):t+1])
		aboveMean := e/hi >= sum/float64(len(around))+delta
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
		cur, end := t, t+s.ms
		for at := t; at < end; at += hopMS {
			// Step 1.1: Put a tick in a rest, a short rest in a note.
			const strikeAfterStartMS, strikeBeforeEndMS = 80, 60
			from, mark, fits := at, step{TickMIDI, drumTickMS}, at+drumTickMS < end
			if s.midi != Rest {
				from, mark = at-drumStrikeGapMS, step{Rest, drumStrikeGapMS}
				fits = at > t+strikeAfterStartMS && at < end-strikeBeforeEndMS && from > cur
			}
			if !hits[at/hopMS] || !fits {
				continue
			}
			// Step 1.2: Keep the part before it.
			if from > cur {
				out = append(out, step{s.midi, from - cur})
			}
			out = append(out, mark)
			cur = from + mark.ms
		}
		// Step 2: Keep the part of the step after the last cut.
		out = append(out, step{s.midi, end - cur})
		t = end
	}
	return out
}

// slideMedian calls each for each of the count rows of src, a matrix of
// cols columns. It gives the median of each column over the 2*half+1 rows
// around row i; the window is shorter at the ends. each must not keep row.
// src holds row r at r mod len(src)/cols, so it can be a ring of 2*half+2
// rows in which each(i) fills row i+half+1.
func slideMedian(src []float64, cols, count, half int, each func(i int, row []float64)) {
	// Step 1: Fill a sorted window per column with free places of +Inf.
	w, rows := 2*half+1, len(src)/cols
	free, row := slices.Repeat([]float64{math.Inf(1)}, cols), make([]float64, cols)
	wins := slices.Repeat(free, w)
	// Step 2: For each row, slide the windows and give their medians.
	for i := -half; i < count; i++ {
		in, out := free, free
		if i+half < count {
			in = src[(i+half)%rows*cols:][:cols]
		}
		if i > half {
			out = src[(i-half-1)%rows*cols:][:cols]
		}
		size := min(i+half+1, count) - max(i-half, 0)
		for c := range cols {
			win := wins[c*w:][:w]
			replaceSorted(win, out[c], in[c])
			row[c] = win[size/2]
		}
		if i >= 0 {
			each(i, row)
		}
	}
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

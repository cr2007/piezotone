package piezotone

import (
	"cmp"
	"math"
	"slices"
)

// Pitch contours after Salamon and Gomez, "Melody extraction from
// polyphonic music signals using pitch contour characteristics", IEEE
// TASLP 20(6), 2012, section III-B. Harmonic summation gives a pitch an
// octave below a source the even partials of that source, so a contour
// that gets almost all of its salience from even partials is a
// subharmonic. docs/adr/0003 gives the evidence.
const (
	peakFrameShare   = 0.7         // a salience peak below this part of the highest peak of its frame is weak (paper: 0.9)
	peakSpread       = 0.9         // a peak more than this many deviations below the mean of the strong peaks is weak
	contourStep      = 0.8         // semitones a contour can move from one frame to the next (paper: 80 cents)
	contourGapFrames = 100 / hopMS // frames of weak peaks a contour can bridge
	minContourFrames = 100 / hopMS // frames of the shortest contour
	maxSubOddShare   = 0.3         // a contour with less of its salience from odd partials is a subharmonic
)

// pitchContour is a run of salience peaks, one per frame from start.
type pitchContour struct {
	start int
	pitch []float64 // semitones from the lowest pitch, with a fraction
}

// maskSubharmonics returns a bitset with one bit per cell of the salience
// grid sal (bit i*cols+c for frame i, column c). It sets the bits on each
// contour that gets less than maxSubOddShare of its salience from odd
// partials (grid odd), so that [viterbi] does not follow a subharmonic of
// the melody.
func maskSubharmonics(sal, odd grid[float64]) []uint64 {
	mask := make([]uint64, (len(sal.v)+63)/64)
	for _, c := range trackContours(sal) {
		if oddShare(sal, odd, c) >= maxSubOddShare {
			continue
		}
		for k, p := range c.pitch {
			base := (c.start + k) * sal.cols
			for col := max(0, int(math.Floor(p))); col <= min(sal.cols-1, int(math.Ceil(p))); col++ {
				mask[uint(base+col)/64] |= 1 << (uint(base+col) % 64)
			}
		}
	}
	return mask
}

// isMasked reports whether bit i of mask is set.
func isMasked(mask []uint64, i int) bool { return mask[uint(i)/64]>>(uint(i)%64)&1 == 1 }

// logSalFloor is the log salience of a masked cell: log(1e-6), the log
// salience of a salience of 0.
var logSalFloor = math.Log(1e-6)

// logSalienceRow puts into row the log salience log(s/best + 1e-6) of
// each value s of the salience row sal, or logSalFloor where bit base+c
// of mask is set.
func logSalienceRow(row, sal []float64, best float64, mask []uint64, base int) {
	row = row[:len(sal)]
	for c, s := range sal {
		if isMasked(mask, base+c) {
			row[c] = logSalFloor
			continue
		}
		row[c] = math.Log(s/best + 1e-6)
	}
}

// framePeaks holds the salience peaks (local maxima) of all frames as a
// structure of arrays, one entry per peak. The peaks of frame i are the
// entries first[i] to first[i+1]-1.
type framePeaks struct {
	pitch []float64 // semitones from the lowest pitch, with a fraction
	sal   []float64
	flags []uint8 // peakStrong and peakUsed
	first []int
}

// Flags of a peak in [framePeaks].
const (
	peakStrong = 1 << iota
	peakUsed
)

// isSalPeak reports whether column c of row is a salience peak, and
// gives the values to its left and right (0 at an edge).
func isSalPeak(row []float64, c int) (l, r float64, ok bool) {
	if c > 0 {
		l = row[c-1]
	}
	if c+1 < len(row) {
		r = row[c+1]
	}
	return l, r, row[c] > l && row[c] >= r
}

// trackContours returns the pitch contours of the salience grid sal. Each
// contour starts at the strongest unused peak and grows in both directions.
func trackContours(sal grid[float64]) []pitchContour {
	// Step 1: Count the peaks of each frame, then allocate them once.
	f := framePeaks{first: make([]int, sal.rows+1)}
	for i := range sal.rows {
		f.first[i+1] = f.first[i]
		for c := range sal.cols {
			if _, _, ok := isSalPeak(sal.row(i), c); ok {
				f.first[i+1]++
			}
		}
	}
	n := f.first[sal.rows]
	f.pitch, f.sal, f.flags = make([]float64, n), make([]float64, n), make([]uint8, n)
	// Step 2: Find the peaks of each frame and mark the strong ones.
	sum, strong := 0.0, 0
	for i := range sal.rows {
		row, j := sal.row(i), f.first[i]
		for c, v := range row {
			if l, r, ok := isSalPeak(row, c); ok {
				off, _ := parabolicPeak(l, v, r)
				f.pitch[j], f.sal[j] = float64(c)+off, v
				j++
			}
		}
		top := 0.0
		for _, v := range f.sal[f.first[i]:f.first[i+1]] {
			top = max(top, v)
		}
		for j := f.first[i]; j < f.first[i+1]; j++ {
			if f.sal[j] >= peakFrameShare*top {
				f.flags[j], sum, strong = peakStrong, sum+f.sal[j], strong+1
			}
		}
	}
	if strong == 0 {
		return nil
	}
	// Step 3: Mark the strong peaks far below the mean as weak.
	mean, sq := sum/float64(strong), 0.0
	for j, v := range f.sal {
		if f.flags[j] == peakStrong {
			sq += (v - mean) * (v - mean)
		}
	}
	std := math.Sqrt(sq / float64(strong))
	type ref struct{ frame, peak int }
	order := make([]ref, 0, strong)
	for i := range sal.rows {
		for j := f.first[i]; j < f.first[i+1]; j++ {
			if f.flags[j] == peakStrong && !(f.sal[j] >= mean-peakSpread*std) {
				f.flags[j] = 0
			}
			if f.flags[j] == peakStrong {
				order = append(order, ref{i, j})
			}
		}
	}
	slices.SortFunc(order, func(a, b ref) int {
		return cmp.Or(cmp.Compare(f.sal[b.peak], f.sal[a.peak]), cmp.Compare(a.peak, b.peak))
	})
	// Step 4: Grow a contour from each unused strong peak, highest first.
	var contours []pitchContour
	var fwd, bwd []float64
	for _, r := range order {
		if f.flags[r.peak]&peakUsed != 0 {
			continue
		}
		f.flags[r.peak] |= peakUsed
		pitch := f.pitch[r.peak]
		fwd, bwd = extendContour(f, r.frame, pitch, 1, fwd[:0]), extendContour(f, r.frame, pitch, -1, bwd[:0])
		if 1+len(fwd)+len(bwd) < minContourFrames {
			continue
		}
		c := pitchContour{start: r.frame - len(bwd), pitch: make([]float64, 0, 1+len(fwd)+len(bwd))}
		for k := len(bwd) - 1; k >= 0; k-- {
			c.pitch = append(c.pitch, bwd[k])
		}
		c.pitch = append(append(c.pitch, pitch), fwd...)
		contours = append(contours, c)
	}
	return contours
}

// extendContour appends to out the pitches of the peaks that continue a
// contour from frame i at pitch in direction d (1 or -1), and returns it.
// It takes the nearest unused strong peak within contourStep semitones in
// each frame, or a weak one for up to contourGapFrames frames. The contour
// ends on a strong peak. It marks the peaks it takes as used.
func extendContour(f framePeaks, i int, pitch float64, d int, out []float64) []float64 {
	var weak [contourGapFrames]int
	gap := 0
	for t := i + d; t >= 0 && t < len(f.first)-1; t += d {
		// Step 1: Take the nearest strong peak, or a weak one in a gap.
		p := nearestPeak(f, t, pitch, peakStrong)
		if p < 0 {
			if gap == contourGapFrames {
				break
			}
			if p = nearestPeak(f, t, pitch, 0); p < 0 {
				break
			}
			weak[gap] = p
			gap++
		} else {
			gap = 0
		}
		f.flags[p] |= peakUsed
		out = append(out, f.pitch[p])
		pitch = f.pitch[p]
	}
	// Step 2: Give back the weak peaks at the end.
	for _, p := range weak[:gap] {
		f.flags[p] &^= peakUsed
	}
	return out[:len(out)-gap]
}

// nearestPeak returns the index of the unused peak of frame t with the
// flags strength (peakStrong or 0) nearest to pitch and less than
// contourStep semitones from it, or -1.
func nearestPeak(f framePeaks, t int, pitch float64, strength uint8) int {
	best, maxDist := -1, contourStep
	for j := f.first[t]; j < f.first[t+1]; j++ {
		if d := math.Abs(f.pitch[j] - pitch); f.flags[j] == strength && d < maxDist {
			best, maxDist = j, d
		}
	}
	return best
}

// oddShare returns the part of the salience of c in the grid sal that
// comes from odd partials (grid odd).
func oddShare(sal, odd grid[float64], c pitchContour) float64 {
	var a, b float64
	for k, p := range c.pitch {
		col := min(sal.cols-1, max(0, int(math.Round(p))))
		a += odd.row(c.start + k)[col]
		b += sal.row(c.start + k)[col]
	}
	return a / b
}

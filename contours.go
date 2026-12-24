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

// salPeak is a local maximum of the salience of one frame.
type salPeak struct {
	pitch        float64 // semitones from the lowest pitch, with a fraction
	sal          float64
	strong, used bool
}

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

// framePeaks holds the salience peaks of all frames in one slice. The
// peaks of frame i are peaks[first[i]:first[i+1]].
type framePeaks struct {
	peaks []salPeak
	first []int
}

// frame returns the peaks of frame i.
func (f framePeaks) frame(i int) []salPeak { return f.peaks[f.first[i]:f.first[i+1]] }

// trackContours returns the pitch contours of the salience grid sal. Each
// contour starts at the strongest unused peak and grows in both directions.
func trackContours(sal grid[float64]) []pitchContour {
	// Step 1: Find the peaks of each frame and mark the strong ones.
	f := framePeaks{first: make([]int, sal.rows+1)}
	sum, strong := 0.0, 0
	for i := range sal.rows {
		row := sal.row(i)
		for c, v := range row {
			l, r := 0.0, 0.0
			if c > 0 {
				l = row[c-1]
			}
			if c+1 < len(row) {
				r = row[c+1]
			}
			if v > l && v >= r {
				off, _ := parabolicPeak(l, v, r)
				f.peaks = append(f.peaks, salPeak{pitch: float64(c) + off, sal: v})
			}
		}
		f.first[i+1] = len(f.peaks)
		top := 0.0
		for _, p := range f.frame(i) {
			top = max(top, p.sal)
		}
		for j := f.first[i]; j < f.first[i+1]; j++ {
			if p := &f.peaks[j]; p.sal >= peakFrameShare*top {
				p.strong, sum, strong = true, sum+p.sal, strong+1
			}
		}
	}
	if strong == 0 {
		return nil
	}
	// Step 2: Mark the strong peaks far below the mean as weak.
	mean, sq := sum/float64(strong), 0.0
	for _, p := range f.peaks {
		if p.strong {
			sq += (p.sal - mean) * (p.sal - mean)
		}
	}
	std := math.Sqrt(sq / float64(strong))
	type ref struct{ frame, peak int }
	order := make([]ref, 0, strong)
	for i := range sal.rows {
		for j := f.first[i]; j < f.first[i+1]; j++ {
			p := &f.peaks[j]
			p.strong = p.strong && p.sal >= mean-peakSpread*std
			if p.strong {
				order = append(order, ref{i, j})
			}
		}
	}
	slices.SortFunc(order, func(a, b ref) int {
		return cmp.Or(cmp.Compare(f.peaks[b.peak].sal, f.peaks[a.peak].sal), cmp.Compare(a.peak, b.peak))
	})
	// Step 3: Grow a contour from each unused strong peak, highest first.
	var contours []pitchContour
	var fwd, bwd []float64
	for _, r := range order {
		p := &f.peaks[r.peak]
		if p.used {
			continue
		}
		p.used = true
		fwd, bwd = extendContour(f, r.frame, p.pitch, 1, fwd[:0]), extendContour(f, r.frame, p.pitch, -1, bwd[:0])
		if 1+len(fwd)+len(bwd) < minContourFrames {
			continue
		}
		c := pitchContour{start: r.frame - len(bwd), pitch: make([]float64, 0, 1+len(fwd)+len(bwd))}
		for k := len(bwd) - 1; k >= 0; k-- {
			c.pitch = append(c.pitch, bwd[k])
		}
		c.pitch = append(append(c.pitch, p.pitch), fwd...)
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
	var weak [contourGapFrames]*salPeak
	gap := 0
	for t := i + d; t >= 0 && t < len(f.first)-1; t += d {
		// Step 1: Take the nearest strong peak, or a weak one in a gap.
		p := nearestPeak(f.frame(t), pitch, true)
		if p == nil {
			if gap == contourGapFrames {
				break
			}
			if p = nearestPeak(f.frame(t), pitch, false); p == nil {
				break
			}
			weak[gap] = p
			gap++
		} else {
			gap = 0
		}
		p.used = true
		out = append(out, p.pitch)
		pitch = p.pitch
	}
	// Step 2: Give back the weak peaks at the end.
	for _, p := range weak[:gap] {
		p.used = false
	}
	return out[:len(out)-gap]
}

// nearestPeak returns the unused peak of the given strength nearest to
// pitch and less than contourStep semitones from it, or nil.
func nearestPeak(ps []salPeak, pitch float64, strong bool) *salPeak {
	var best *salPeak
	maxDist := contourStep
	for j := range ps {
		p := &ps[j]
		if d := math.Abs(p.pitch - pitch); !p.used && p.strong == strong && d < maxDist {
			best, maxDist = p, d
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

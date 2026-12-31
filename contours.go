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

// maskSubharmonics sets the cells of the salience grid sal to 0 on each
// contour that gets less than maxSubOddShare of its salience from odd
// partials (grid odd), so that [viterbi] does not follow a subharmonic of
// the melody.
func maskSubharmonics(sal, odd grid[float64]) {
	keep := func(c pitchContour) bool { return oddShare(sal, odd, c) >= maxSubOddShare }
	for _, c := range slices.DeleteFunc(trackContours(sal), keep) {
		for k, p := range c.pitch {
			row := sal.row(c.start + k)
			clear(row[max(0, int(math.Floor(p))):min(len(row), int(math.Ceil(p))+1)])
		}
	}
}

// Flags of a cell of the salience grid that is a peak (a local maximum of
// its frame). The flags of all other cells are 0.
const (
	weakPeak = 1 << iota
	strongPeak
	usedPeak
)

// markPeaks sets the flags of the peaks in the salience row of one frame.
// A peak below peakFrameShare of the highest peak is weak.
func markPeaks(row []float64, flags []uint8) {
	top, l := 0.0, 0.0
	for c, v := range row {
		if v > l && (c+1 == len(row) || v >= row[c+1]) {
			flags[c], top = weakPeak, max(top, v)
		}
		l = v
	}
	for c, v := range row {
		if flags[c] == weakPeak && v >= peakFrameShare*top {
			flags[c] = strongPeak
		}
	}
}

// peakPitch returns the pitch of the peak in column c of row, in semitones
// from the lowest pitch, with a fraction. The salience is 0 outside row.
func peakPitch(row []float64, c int) float64 {
	l, r := 0.0, 0.0
	if c > 0 {
		l = row[c-1]
	}
	if c+1 < len(row) {
		r = row[c+1]
	}
	offset, _ := parabolicPeak(l, row[c], r)
	return float64(c) + offset
}

// trackContours returns the pitch contours of the salience grid sal. Each
// contour starts at the strongest unused peak and grows in both directions.
func trackContours(sal grid[float64]) []pitchContour {
	// Step 1: Find the peaks of each frame and list the strong ones.
	flags := newGrid[uint8](sal.rows, sal.cols)
	eachFrame(sal.rows, func(i int) { markPeaks(sal.row(i), flags.row(i)) })
	var strong []int
	sum, sq := 0.0, 0.0
	for i, f := range flags.v {
		if f == strongPeak {
			strong, sum = append(strong, i), sum+sal.v[i]
		}
	}
	// Step 2: Mark the strong peaks far below the mean as weak.
	mean := sum / float64(len(strong))
	for _, i := range strong {
		sq += (sal.v[i] - mean) * (sal.v[i] - mean)
	}
	std := math.Sqrt(sq / float64(len(strong)))
	strong = slices.DeleteFunc(strong, func(i int) bool {
		isWeak := sal.v[i] < mean-peakSpread*std
		if isWeak {
			flags.v[i] = weakPeak
		}
		return isWeak
	})
	slices.SortFunc(strong, func(a, b int) int {
		return cmp.Or(cmp.Compare(sal.v[b], sal.v[a]), cmp.Compare(a, b))
	})
	// Step 3: Grow a contour from each unused strong peak, highest first.
	var contours []pitchContour
	var fwd, bwd []float64
	for _, i := range strong {
		if flags.v[i]&usedPeak != 0 {
			continue
		}
		flags.v[i] |= usedPeak
		t := i / sal.cols
		pitch := peakPitch(sal.row(t), i%sal.cols)
		fwd, bwd = extendContour(sal, flags, t, pitch, 1, fwd[:0]), extendContour(sal, flags, t, pitch, -1, bwd[:0])
		if 1+len(fwd)+len(bwd) >= minContourFrames {
			slices.Reverse(bwd)
			contours = append(contours, pitchContour{t - len(bwd), slices.Concat(bwd, []float64{pitch}, fwd)})
		}
	}
	return contours
}

// extendContour appends to out the pitches of the peaks that continue a
// contour from frame i at pitch in direction d (1 or -1), and returns it.
// It takes the nearest unused strong peak within contourStep semitones in
// each frame, or a weak one for up to contourGapFrames frames. The contour
// ends on a strong peak. It marks the peaks it takes as used in flags.
func extendContour(sal grid[float64], flags grid[uint8], i int, pitch float64, d int, out []float64) []float64 {
	var weak [contourGapFrames]*uint8
	gap := 0
	for t := i + d; t >= 0 && t < sal.rows; t += d {
		// Step 1: Take the nearest strong peak, or a weak one in a gap.
		p, at := nearestPeak(sal.row(t), flags.row(t), pitch, strongPeak)
		if p != nil {
			gap = 0
		} else {
			if gap == contourGapFrames {
				break
			}
			if p, at = nearestPeak(sal.row(t), flags.row(t), pitch, weakPeak); p == nil {
				break
			}
			weak[gap] = p
			gap++
		}
		*p |= usedPeak
		out, pitch = append(out, at), at
	}
	// Step 2: Give back the weak peaks at the end.
	for _, p := range weak[:gap] {
		*p &^= usedPeak
	}
	return out[:len(out)-gap]
}

// nearestPeak returns the flags and the pitch of the unused peak of
// strength (strongPeak or weakPeak) in the salience row of a frame that is
// nearest to pitch and less than contourStep semitones from it, or nil. A
// peak is less than 1 column from its pitch.
func nearestPeak(row []float64, flags []uint8, pitch float64, strength uint8) (best *uint8, at float64) {
	maxDist := contourStep
	for c := max(0, int(pitch)-1); c < min(len(row), int(pitch)+3); c++ {
		if flags[c] != strength {
			continue
		}
		p := peakPitch(row, c)
		if d := math.Abs(p - pitch); d < maxDist {
			best, at, maxDist = &flags[c], p, d
		}
	}
	return best, at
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

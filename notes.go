package piezotone

import (
	"math"
	"slices"
)

const (
	snapBackMS = 80
	splitRise  = 2.0
	scoopMS    = 80
)

// median returns, for each label, the median of the win labels around it.
// The window is shorter at the ends.
func median(labels []int, win int) []int {
	out := make([]int, len(labels))
	buf := make([]int, 0, win)
	for i := range labels {
		buf = append(buf[:0], labels[max(0, i-win/2):min(len(labels), i+win/2+1)]...)
		slices.Sort(buf)
		out[i] = buf[len(buf)/2]
	}
	return out
}

// segment turns frame labels into steps of hopMS per frame. A run shorter
// than minFrames joins the step before it. A short note at the start joins
// the next run; a short rest at the start stays.
func segment(labels []int, minFrames int) []step {
	// Step 1: Count the frames of each run of equal labels.
	type seg struct{ label, frames int }
	var segs []seg
	for _, l := range labels {
		switch {
		case len(segs) > 0 && segs[len(segs)-1].label == l:
			segs[len(segs)-1].frames++
		default:
			segs = append(segs, seg{l, 1})
		}
	}
	// Step 2: Join each short run to a neighbor.
	var out []seg
	for i, s := range segs {
		short := s.frames < minFrames
		shortNoteAtStart := short && s.label != Rest && i+1 < len(segs)
		switch {
		case short && len(out) > 0:
			out[len(out)-1].frames += s.frames
		case shortNoteAtStart:
			segs[i+1].frames += s.frames
		case len(out) > 0 && out[len(out)-1].label == s.label:
			out[len(out)-1].frames += s.frames
		default:
			out = append(out, s)
		}
	}
	// Step 3: Turn the frame counts into milliseconds.
	var notes []step
	for _, s := range out {
		notes = append(notes, step{s.label, s.frames * hopMS})
	}
	return notes
}

// onsetPeaks marks the note starts in the short log spectrum L. A start
// is a frame whose spectral flux is the largest within 3 frames, and more
// than the mean flux of the 21 frames around it by 0.05 of the top flux.
func onsetPeaks(L grid[float32]) []bool {
	// Step 1: Sum the rise of each bin from the frame before.
	n := L.rows
	f := make([]float64, n)
	top := 0.0
	for i := 1; i < n; i++ {
		cur, prev := L.row(i), L.row(i-1)
		for j := range cur {
			f[i] += math.Max(0, float64(cur[j])-float64(prev[j]))
		}
		top = math.Max(top, f[i])
	}
	pk := make([]bool, n)
	if top == 0 {
		return pk
	}
	// Step 2: Mark each flux top that is above the mean around it.
	const maxFrames, meanFrames, minRise = 3, 10, 0.05
	for i := range f {
		m, c, isLocalMax := 0.0, 0, true
		for j := max(0, i-meanFrames); j <= min(n-1, i+meanFrames); j++ {
			m += f[j]
			c++
			if j >= i-maxFrames && j <= i+maxFrames && f[j] > f[i] {
				isLocalMax = false
			}
		}
		pk[i] = isLocalMax && f[i]/top > m/float64(c)/top+minRise
	}
	return pk
}

// snapStarts moves the start of each pitched note back to the nearest
// onset up to snapBackMS before it. It moves a start only when the
// step before keeps minF frames, or one frame for a rest. It changes
// steps in place.
func snapStarts(steps []step, onsets []bool, minF int) []step {
	f := 0
	for k := range steps {
		start := f
		f += steps[k].ms / hopMS
		if k == 0 || steps[k].midi == Rest {
			continue
		}
		// Step 1: Find the nearest onset up to snapBackMS before the start.
		best := -1
		for d := -snapBackMS / hopMS; d <= 0; d++ {
			i := start + d
			isOnset := i >= 0 && i < len(onsets) && onsets[i]
			if isOnset {
				best = i
			}
		}
		if best < 0 || best == start {
			continue
		}
		// Step 2: Move the start when the step before stays long enough.
		shift := best - start
		prev := steps[k-1].ms/hopMS + shift
		prevKeepsMinNote := prev >= minF
		prevRestKeepsAFrame := steps[k-1].midi == Rest && prev >= 1
		if prevKeepsMinNote || prevRestKeepsAFrame {
			steps[k-1].ms += shift * hopMS
			steps[k].ms -= shift * hopMS
		}
	}
	return steps
}

// splitRepeats splits a pitched note of 2*minF frames or more at each
// new attack of its pitch: a top above splitRise of the rise at its first
// 6 partials, less the rise between them. Each part keeps minF frames. L
// is the short log spectrum of audio at rate.
func splitRepeats(steps []step, L grid[float32], rate, minF int) []step {
	// Step 1: Define a pitch band in bins and its rise in 20 ms.
	ss := 2 * L.cols
	band := func(hz float64) [2]int {
		return [2]int{int(hz * math.Pow(2, -0.5/12) * float64(ss) / float64(rate)), int(math.Ceil(hz * math.Pow(2, 0.5/12) * float64(ss) / float64(rate)))}
	}
	rise := func(b [2]int, i int) float64 {
		x, y := 0.0, 0.0
		for j := b[0]; j <= b[1]; j++ {
			x, y = math.Max(x, float64(L.v[i*L.cols+j])), math.Max(y, float64(L.v[(i-2)*L.cols+j]))
		}
		return math.Max(0, x-y)
	}
	var out []step
	f := 0
	for _, s := range steps {
		// Step 2: Keep a rest and a short note as they are.
		k := s.ms / hopMS
		if s.midi == Rest || k < 2*minF {
			out = append(out, s)
			f += k
			continue
		}
		// Step 3: Find the bands at the partials and between them.
		var parts, mids [][2]int
		const repeatPartials = 6
		for h := 1; h <= repeatPartials; h++ {
			p, m := band(MIDIHz(s.midi)*float64(h)), band(MIDIHz(s.midi)*(float64(h)+0.5))
			if m[1] >= ss/2 {
				break
			}
			parts, mids = append(parts, p), append(mids, m)
		}
		// Step 4: Split the note at each top of the partial rise.
		pf := func(i int) float64 {
			v := 0.0
			for h := range parts {
				v += math.Max(0, rise(parts[h], i)-rise(mids[h], i))
			}
			return v
		}
		last := f
		for i := max(f+minF, 3); i <= f+k-minF && i+1 < L.rows; i++ {
			if i-last >= minF && pf(i) > splitRise && pf(i) >= pf(i-1) && pf(i) >= pf(i+1) {
				out = append(out, step{s.midi, (i - last) * hopMS})
				last = i
			}
		}
		out = append(out, step{s.midi, s.ms - (last-f)*hopMS})
		f += k
	}
	return out
}

// absorbScoops joins each scoop to the next note and returns the new
// steps. A scoop is a pitched note of scoopMS or less before a pitched
// note that is within 2 semitones and at least twice as long. It changes
// the lengths in steps.
func absorbScoops(steps []step) []step {
	var out []step
	for k := 0; k < len(steps); k++ {
		s := steps[k]
		shortWithNext := k+1 < len(steps) && s.midi != Rest && s.ms <= scoopMS
		if shortWithNext {
			nx := steps[k+1]
			scoopsIntoNext := nx.midi != Rest && iabs(nx.midi-s.midi) <= 2 && nx.ms >= 2*s.ms
			if scoopsIntoNext {
				steps[k+1].ms += s.ms
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

// fixSpikes gives a note the pitch of a pitched neighbor when the note is
// 12, 19 or 24 semitones above it, and 12 or more above the other pitched
// neighbor. Such a note is a partial of the neighbor. The neighbor before
// wins. It changes steps in place.
func fixSpikes(steps []step) []step {
	// Step 1: Find the nearest pitched neighbor on each side.
	nb := func(i, d int) int {
		for j := i + d; j >= 0 && j < len(steps); j += d {
			if steps[j].midi != Rest {
				return steps[j].midi
			}
		}
		return Rest
	}
	// Step 2: Give each spike the pitch of the neighbor it comes from.
	for i, s := range steps {
		if s.midi == Rest {
			continue
		}
		for _, d := range []int{-1, 1} {
			p, q := nb(i, d), nb(i, -d)
			nearOtherNeighbor := q != Rest && s.midi-q < 12
			if p == Rest || nearOtherNeighbor {
				continue
			}
			interval := s.midi - p
			isPartial := interval == 12 || interval == 19 || interval == 24
			if isPartial {
				steps[i].midi = p
				break
			}
		}
	}
	return steps
}

// iabs returns the absolute value of x.
func iabs(x int) int { return max(x, -x) }

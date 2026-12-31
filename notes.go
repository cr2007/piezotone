package piezotone

import (
	"math"
	"slices"
)

const (
	snapBackMS   = 80   // a note start moves back to an attack up to this far
	onsetRise    = 0.05 // an onset is this part of the top flux above the mean flux around it
	attackRise   = 0.15 // an attack that may move a note start is this part above it
	splitRise    = 2.0  // a repeated note splits where the rise at its partials is above this
	scoopMS      = 80   // a scoop into the next note is this long or shorter
	farSemitones = 12   // a note this far from the notes around it may be noise
	noisierDB    = 6    // a far note this much flatter than the notes around it is noise
	quietDB      = -5   // a far note this much quieter than the notes around it is a breath
	vibratoMS    = 100  // a vibrato step is this long or shorter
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
		if len(segs) > 0 && segs[len(segs)-1].label == l {
			segs[len(segs)-1].frames++
			continue
		}
		segs = append(segs, seg{l, 1})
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

// onsetPeaks marks the onsets and the attacks in the short log spectrum
// L. An onset is a frame whose spectral flux is the largest within 3
// frames, and more than the mean flux of the 21 frames around it by
// onsetRise of the top flux. An attack is more than that mean by
// attackRise. Each bin rises from the largest of the 3 bins around it in
// the frame before, so a partial that moves by one bin is no onset
// (SuperFlux, Bock and Widmer, DAFx 2013).
func onsetPeaks(L grid[float32]) (onsets, attacks []bool) {
	// Step 1: Sum the rise of each bin over 3 bins before.
	n := L.rows
	f := make([]float64, n)
	eachFrame(n, func(i int) { f[i] = flux(L.row(i), L.row(max(0, i-1))) })
	top := slices.Max(f)
	onsets, attacks = make([]bool, n), make([]bool, n)
	if top == 0 {
		return onsets, attacks
	}
	// Step 2: Mark each flux top that is above the mean around it.
	const maxFrames, meanFrames = 3, 10
	for i := range f {
		m, c, isLocalMax := 0.0, 0, true
		for j := max(0, i-meanFrames); j <= min(n-1, i+meanFrames); j++ {
			m += f[j]
			c++
			if j >= i-maxFrames && j <= i+maxFrames && f[j] > f[i] {
				isLocalMax = false
			}
		}
		mean := m / float64(c) / top
		onsets[i] = isLocalMax && f[i]/top > mean+onsetRise
		attacks[i] = isLocalMax && f[i]/top > mean+attackRise
	}
	return onsets, attacks
}

// flux returns the summed rise of each bin of the row cur over the largest
// of the 3 bins around it in the row prev.
func flux(cur, prev []float32) float64 {
	sum, left, mid := 0.0, prev[0], prev[0]
	for j, v := range cur {
		right := prev[min(len(prev)-1, j+1)]
		sum += max(0, float64(v)-float64(max(left, mid, right)))
		left, mid = mid, right
	}
	return sum
}

// snapStarts moves the start of each pitched note back to the nearest
// attack up to snapBackMS before it, or to the nearest onset when the
// note repeats the pitch before. It moves a start only when the step
// before keeps minF frames, or one frame for a rest. It changes steps
// in place.
func snapStarts(steps []step, onsets, attacks []bool, minF int) []step {
	f := 0
	for k := range steps {
		start := f
		f += steps[k].ms / hopMS
		if k == 0 || steps[k].midi == Rest {
			continue
		}
		// Step 1: Find the nearest peak up to snapBackMS before the start.
		peaks := attacks
		if steps[k-1].midi == steps[k].midi {
			peaks = onsets
		}
		best := -1
		for d := -snapBackMS / hopMS; d <= 0; d++ {
			i := start + d
			isPeak := i >= 0 && i < len(peaks) && peaks[i]
			if isPeak {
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
			x, y = max(x, float64(L.v[i*L.cols+j])), max(y, float64(L.v[(i-2)*L.cols+j]))
		}
		return max(0, x-y)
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
		const repeatPartials = 6
		var parts, mids [repeatPartials][2]int
		n := 0
		for h := 1; h <= repeatPartials; h++ {
			p, m := band(MIDIHz(s.midi)*float64(h)), band(MIDIHz(s.midi)*(float64(h)+0.5))
			if m[1] >= ss/2 {
				break
			}
			parts[n], mids[n] = p, m
			n++
		}
		// Step 4: Split the note at each top of the partial rise.
		pf := func(i int) float64 {
			v := 0.0
			for h := range n {
				v += max(0, rise(parts[h], i)-rise(mids[h], i))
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
	for k, s := range steps {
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

// dropNoiseNotes turns a pitched note into a rest when it is farSemitones
// or more from more than half of up to 2 pitched notes on each side, and
// its spectral flatness is noisierDB or more above theirs or its level
// quietDB or more below theirs. Such a note comes from a consonant or a breath. rms
// is the level and L the short log spectrum of each frame. It changes steps
// in place.
func dropNoiseNotes(steps []step, rms []float64, L grid[float32]) []step {
	// Step 1: Find the first frame and the level of each step.
	first, level := make([]int, len(steps)), make([]float64, len(steps))
	ofStep := func(i int, perFrame []float64) []float64 {
		end := min(first[i]+steps[i].ms/hopMS, len(perFrame))
		return perFrame[min(first[i], end):end]
	}
	var pitched []int
	f := 0
	for i, s := range steps {
		first[i] = f
		level[i] = 20 * math.Log10(mean(ofStep(i, rms)))
		if s.midi != Rest {
			pitched = append(pitched, i)
		}
		f += s.ms / hopMS
	}
	// Step 2: Find the far notes that are quiet, or that can be noise.
	const toFind = 1
	flat := make([]float64, L.rows)
	near := func(k int) []int { return pitched[max(0, k-2):min(len(pitched), k+3)] }
	var drop, noisy []int
	for k, i := range pitched {
		var levels [4]float64
		n, far := 0, 0
		for _, j := range near(k) {
			if j != i {
				levels[n] = level[j]
				n++
				if iabs(steps[i].midi-steps[j].midi) >= farSemitones {
					far++
				}
			}
		}
		if n < 2 || 2*far <= n {
			continue
		}
		if level[i]-medianOf(levels[:n]) <= quietDB {
			drop = append(drop, i)
			continue
		}
		noisy = append(noisy, k)
		for _, j := range near(k) {
			frames := ofStep(j, flat)
			for t := range frames {
				frames[t] = toFind
			}
		}
	}
	// Step 3: Find the flatness of each frame of these notes once.
	eachFrame(L.rows, func(t int) {
		if flat[t] == toFind {
			flat[t] = flatnessDB(L.row(t))
		}
	})
	for _, k := range noisy {
		var around [4]float64
		n := 0
		for _, j := range near(k) {
			if j != pitched[k] {
				around[n] = medianOf(ofStep(j, flat))
				n++
			}
		}
		if medianOf(ofStep(pitched[k], flat))-medianOf(around[:n]) >= noisierDB {
			drop = append(drop, pitched[k])
		}
	}
	// Step 4: Turn them into rests after the search.
	for _, i := range drop {
		steps[i].midi = Rest
	}
	return steps
}

// flatnessDB returns the spectral flatness in dB of a row of the short log
// spectrum: the geometric mean of the power over its arithmetic mean,
// without the DC bin, and at least -60 dB, the value of a pure tone
// (Johnston, IEEE JSAC 6(2), 1988). It is 0 dB for white noise.
func flatnessDB(row []float32) float64 {
	var logSum, sum float64
	for _, v := range row[1:] {
		m := math.Expm1(float64(v))
		p := m*m + 1e-12
		logSum += math.Log(p)
		sum += p
	}
	n := float64(len(row) - 1)
	return max(-60, 10*(logSum/n-math.Log(sum/n))/math.Ln10)
}

// mean returns the mean of v, or 0 for no values.
func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

// medianOf returns the median of v, the mean of the 2 middle values for an
// even count, or NaN for no values. It sorts v.
func medianOf(v []float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	slices.Sort(v)
	return (v[(len(v)-1)/2] + v[len(v)/2]) / 2
}

// joinVibrato joins vibrato at a semitone border into the note around it
// and returns the new steps. A step that starts within 2 frames of an
// onset stays a note.
func joinVibrato(steps []step, onsets []bool) []step {
	return holdNotes(joinABA(steps, onsets), onsets)
}

// joinABA joins a pitched step B of vibratoMS or less, 1 semitone from
// equal pitched steps A on both sides, into one note of pitch A.
func joinABA(steps []step, onsets []bool) []step {
	var out []step
	f := 0
	for k := 0; k < len(steps); k++ {
		s := steps[k]
		if len(out) > 0 && k+1 < len(steps) {
			a, c := out[len(out)-1], steps[k+1]
			isABA := s.midi != Rest && a.midi != Rest && a.midi == c.midi && iabs(s.midi-a.midi) == 1 && s.ms <= vibratoMS
			noAttack := !onsetNear(onsets, f) && !onsetNear(onsets, f+s.ms/hopMS)
			if isABA && noAttack {
				out[len(out)-1].ms += s.ms + c.ms
				f += (s.ms + c.ms) / hopMS
				k++
				continue
			}
		}
		out = append(out, s)
		f += s.ms / hopMS
	}
	return out
}

// holdNotes joins a pitched step shorter than vibratoMS, 1 semitone or
// less from the pitched note before it, into that note. The note takes
// the median pitch of its frames. This is the hysteresis of SiPTH
// (Molina et al., IEEE/ACM TASLP 2015). Pitches are MIDI numbers 0 to
// 127.
func holdNotes(steps []step, onsets []bool) []step {
	var out []step
	var frames [128]int
	lo, hi := 0, -1
	f := 0
	for _, s := range steps {
		start := f
		f += s.ms / hopMS
		// Step 1: Join a short departure with no onset into the note.
		if len(out) > 0 {
			cur := &out[len(out)-1]
			isDeparture := s.midi != Rest && cur.midi != Rest && iabs(s.midi-cur.midi) <= 1 && s.ms < vibratoMS
			if isDeparture && !onsetNear(onsets, start) {
				frames[s.midi] += s.ms
				lo, hi = min(lo, s.midi), max(hi, s.midi)
				cur.ms += s.ms
				cur.midi = lo + weightedMedian(frames[lo:hi+1])
				continue
			}
		}
		// Step 2: Start a new note and count its frames.
		out = append(out, s)
		clear(frames[lo : hi+1])
		lo, hi = 0, -1
		if s.midi != Rest {
			frames[s.midi], lo, hi = s.ms, s.midi, s.midi
		}
	}
	return out
}

// onsetNear reports whether an onset lies within 2 frames of frame i.
func onsetNear(onsets []bool, i int) bool {
	return slices.Contains(onsets[max(0, min(len(onsets), i-2)):max(0, min(len(onsets), i+3))], true)
}

// weightedMedian returns the index of w at half of the summed weights.
func weightedMedian(w []int) int {
	total := 0
	for _, v := range w {
		total += v
	}
	acc := 0
	for k, v := range w {
		acc += v
		if 2*acc >= total {
			return k
		}
	}
	return len(w) - 1
}

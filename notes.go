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

func segment(labels []int, minFrames int) []step {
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
	var notes []step
	for _, s := range out {
		notes = append(notes, step{s.label, s.frames * hopMS})
	}
	return notes
}

func onsetPeaks(L grid[float32]) []bool {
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

func snapStarts(steps []step, pk []bool, minF int) []step {
	f := 0
	for k := range steps {
		start := f
		f += steps[k].ms / hopMS
		if k == 0 || steps[k].midi == Rest {
			continue
		}
		best := -1
		for d := -snapBackMS / hopMS; d <= 0; d++ {
			i := start + d
			isOnset := i >= 0 && i < len(pk) && pk[i]
			if isOnset {
				best = i
			}
		}
		if best < 0 || best == start {
			continue
		}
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

func splitRepeats(steps []step, L grid[float32], rate, minF int) []step {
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
		k := s.ms / hopMS
		if s.midi == Rest || k < 2*minF {
			out = append(out, s)
			f += k
			continue
		}
		var parts, mids [][2]int
		const repeatPartials = 6
		for h := 1; h <= repeatPartials; h++ {
			p, m := band(MIDIHz(s.midi)*float64(h)), band(MIDIHz(s.midi)*(float64(h)+0.5))
			if m[1] >= ss/2 {
				break
			}
			parts, mids = append(parts, p), append(mids, m)
		}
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

func fixSpikes(steps []step) []step {
	nb := func(i, d int) int {
		for j := i + d; j >= 0 && j < len(steps); j += d {
			if steps[j].midi != Rest {
				return steps[j].midi
			}
		}
		return Rest
	}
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

func iabs(x int) int { return max(x, -x) }

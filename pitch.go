package piezotone

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"math/cmplx"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
)

// PCMOptions tunes FromPCM. Zero values use the defaults in brackets.
type PCMOptions struct {
	MinHz, MaxHz float64 // pitch search range [80, 5000]; notes stop at MIDI 127 (12.5 kHz)
	Voicing      float64 // a frame whose best pitch is less than this many times the mean is unvoiced [3]
	SilenceDB    float64 // a frame this far below the loudest frame is silent [-30]
	MinNoteMS    int     // shorter segments join the segment before them [60]
	Drums        bool    // strike held notes again on drum hits and put a tick on hits in rests
}

// TickMIDI is the pitch of a drum tick in a rest (C7).
const TickMIDI = 96

const (
	hopMS               = 10
	partials            = 8
	partialDecay        = 0.8
	jumpCostPerSemitone = 0.15

	snapBackMS      = 80
	splitRise       = 2.0
	drumStrikeGapMS = 25
	drumTickMS      = 15
	scoopMS         = 80
)

// FromPCM finds the main melody of mono samples and cuts it into notes. For
// each 10 ms frame it sums the spectrum at the first partials of every
// semitone (harmonic summation, Klapuri, ISMIR 2006), then picks the
// smoothest strong path through the frames (Viterbi). This keeps the melody
// over a quieter backing chord or bass. It does not work for music in which
// no one voice is clearly the loudest. When it finds no pitched note, the
// error is a *NoNotesError. A sample that is NaN or infinite counts as 0.
// Audio longer than 30 min, or 30 min of 48 kHz samples at a higher rate, is an error.
// docs/adr/0003 gives the steps, their sources and the evidence.
func FromPCM(samples []float32, rate int, o PCMOptions) ([]Note, error) {
	const minRateForOneSamplePerHop = 1000 / hopMS
	if rate < minRateForOneSamplePerHop || rate > 1_000_000 {
		return nil, fmt.Errorf("piezotone: sample rate %d Hz is not in %d Hz to 1 MHz", rate, minRateForOneSamplePerHop)
	}
	if tooLong(len(samples), rate) {
		return nil, errTooLong
	}
	o.MinHz = cmp.Or(o.MinHz, 80)
	o.MaxHz = cmp.Or(o.MaxHz, 5000)
	o.Voicing = cmp.Or(o.Voicing, 3)
	o.SilenceDB = cmp.Or(o.SilenceDB, -30)
	o.MinNoteMS = cmp.Or(o.MinNoteMS, 60)
	if len(samples) == 0 {
		return nil, &NoNotesError{PeakDB: math.Inf(-1), RMSDB: math.Inf(-1), Voicing: o.Voicing}
	}

	lo := max(1, int(math.Ceil(midiOf(o.MinHz))))
	hi := min(127, int(math.Floor(midiOf(o.MaxHz))))
	if lo > hi || MIDIHz(lo) >= float64(rate)/2 {
		return nil, errors.New("piezotone: the pitch range is empty at this sample rate")
	}
	size := largestPow2UpTo(rate / 10)
	n := (len(samples)*1000 + rate*hopMS - 1) / (rate * hopMS)
	notFinite := func(v float32) bool { return math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) }
	if slices.ContainsFunc(samples, notFinite) {
		samples = slices.Clone(samples)
		for i, v := range samples {
			if notFinite(v) {
				samples[i] = 0
			}
		}
	}

	rms := frameRMS(samples, n, rate, rate*25/1000)
	peak := slices.Max(rms)
	floor := peak * math.Pow(10, o.SilenceDB/20)

	nc := hi - lo + 1
	win := hann(size)
	nn := &NoNotesError{Seconds: float64(len(samples)) / float64(rate), Frames: n, Voicing: o.Voicing}
	logSal := newGrid[float64](n, nc)
	voiced := make([]bool, n)
	var mu sync.Mutex
	plan := newMagFFT(size)
	inBlocks(n, func() func(from, to int) {
		spec := plan.withBuffer()
		frame := make([]float64, size)
		mag := make([]float64, size/2)
		sal := make([]float64, nc)
		return func(from, to int) {
			framesVoiced, bestContrast := 0, 0.0
			for i := from; i < to; i++ {
				silent := rms[i] <= floor || peak == 0
				if silent {
					continue
				}
				windowed(frame, samples, frameSample(i, rate)-size/2, win)
				best, contrast := harmonicSalience(spec, frame, mag, sal, lo, rate)
				noPartialInRange := best == 0
				if noPartialInRange {
					continue
				}
				bestContrast = max(bestContrast, contrast)
				if contrast < o.Voicing {
					continue
				}
				framesVoiced++
				voiced[i] = true
				row := logSal.row(i)
				for c, s := range sal {
					row[c] = math.Log(s/best + 1e-6)
				}
			}
			mu.Lock()
			nn.Voiced += framesVoiced
			nn.BestContrast = max(nn.BestContrast, bestContrast)
			mu.Unlock()
		}
	})

	midiPerFrame := make([]int, n)
	for i := range midiPerFrame {
		midiPerFrame[i] = Rest
	}
	for _, run := range voicedRuns(voiced) {
		for k, c := range viterbi(logSal.sub(run[0], run[1])) {
			midiPerFrame[run[0]+k] = lo + c
		}
	}
	minF := max(1, o.MinNoteMS/hopMS)
	steps := segment(median(midiPerFrame, 5), minF)
	L := shortLogSpec(samples, n, rate)
	onsets := onsetPeaks(L)
	steps = splitRepeats(steps, L, rate, minF)
	steps = absorbScoops(steps)
	steps = snapStarts(steps, onsets, minF)
	steps = fixSpikes(steps)
	if o.Drums {
		steps = addDrums(steps, drumOnsets(L))
	}
	if !slices.ContainsFunc(steps, func(s step) bool { return s.midi != Rest }) {
		var e float64
		for _, v := range samples {
			e += float64(v) * float64(v)
			nn.PeakDB = max(nn.PeakDB, math.Abs(float64(v)))
		}
		nn.RMSDB = 20 * math.Log10(math.Sqrt(e/float64(max(1, len(samples)))))
		nn.PeakDB = 20 * math.Log10(nn.PeakDB)
		return nil, nn
	}
	return timed(steps), nil
}

// NoNotesError tells why FromPCM found no note.
type NoNotesError struct {
	Seconds       float64 // length of the audio
	PeakDB, RMSDB float64 // loudness in dBFS
	Frames        int     // 10 ms analysis frames
	Voiced        int     // frames with a pitch
	BestContrast  float64 // highest ratio of best pitch to mean pitch of all frames that are not silent; 0 if no such frame has a partial in the pitch range
	Voicing       float64 // voicing threshold in use
}

func (e *NoNotesError) Error() string {
	pct := 0.0
	if e.Frames > 0 {
		pct = 100 * float64(e.Voiced) / float64(e.Frames)
	}
	return fmt.Sprintf("piezotone: found no notes in %.1f s of audio: peak %.1f dBFS, RMS %.1f dBFS, %.0f%% voiced frames, best pitch contrast %.1f (voicing %.1f)",
		e.Seconds, e.PeakDB, e.RMSDB, pct, e.BestContrast, e.Voicing)
}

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

type magFFT struct {
	z, unpack, stageTw []complex128
	swaps              [][2]int32
}

func newMagFFT(n int) magFFT {
	h := n / 2
	f := magFFT{z: make([]complex128, h), unpack: make([]complex128, h)}
	tw := make([]complex128, h)
	for k := range tw {
		tw[k] = cmplx.Exp(complex(0, -2*math.Pi*float64(k)/float64(n)))
		f.unpack[k] = 0.5i * tw[k]
	}
	for i, j := 1, 0; i < h; i++ {
		bit := h >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j |= bit
		if i < j {
			f.swaps = append(f.swaps, [2]int32{int32(i), int32(j)})
		}
	}
	for half := 1; half < h; half <<= 1 {
		step := h / half
		for k := range half {
			f.stageTw = append(f.stageTw, tw[k*step])
		}
	}
	return f
}

func (f magFFT) withBuffer() magFFT {
	f.z = make([]complex128, len(f.z))
	return f
}

func (f magFFT) run(x, mag []float64) (top float64) {
	h := len(f.z)
	for m := range f.z {
		f.z[m] = complex(x[2*m], x[2*m+1])
	}
	fft(f.z, f.swaps, f.stageTw)
	for k := range h {
		a, b := f.z[k], cmplx.Conj(f.z[(h-k)&(h-1)])
		v := 0.5*(a+b) - f.unpack[k]*(a-b)
		mag[k] = math.Sqrt(real(v)*real(v) + imag(v)*imag(v))
		top = max(top, mag[k])
	}
	return top
}

func fft(x []complex128, swaps [][2]int32, stageTw []complex128) {
	for _, p := range swaps {
		x[p[0]], x[p[1]] = x[p[1]], x[p[0]]
	}
	n := len(x)
	for half := 1; half < n; half <<= 1 {
		w := stageTw[:half]
		stageTw = stageTw[half:]
		for start := 0; start < n; start += 2 * half {
			lo, hi := x[start:][:len(w)], x[start+half:][:len(w)]
			for k, t := range w {
				a, b := lo[k], hi[k]*t
				lo[k], hi[k] = a+b, a-b
			}
		}
	}
}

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

func shortLogSpec(samples []float32, n, rate int) grid[float32] {
	ss := largestPow2UpTo(rate * 25 / 1000)
	win := hann(ss)
	L := newGrid[float32](n, ss/2)
	plan := newMagFFT(ss)
	inBlocks(n, func() func(from, to int) {
		spec := plan.withBuffer()
		frame, mag := make([]float64, ss), make([]float64, ss/2)
		return func(from, to int) {
			for i := from; i < to; i++ {
				windowed(frame, samples, frameSample(i, rate)-ss/2, win)
				row := L.row(i)
				spec.run(frame, mag)
				for j := range row {
					row[j] = float32(math.Log1p(100 * mag[j] / float64(ss)))
				}
			}
		}
	})
	return L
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

func drumOnsets(L grid[float32]) []bool {
	n, nb := L.rows, L.cols
	const medianHalf, margin = 8, 3
	env := make([]float64, n)
	percussivePart, cur, prev := make([]float64, nb), make([]float64, nb), make([]float64, nb)
	keepPercussive := func(k int, m []float64) { percussivePart[k] = m[0] }
	slideMedian(L.v, nb, n, medianHalf, func(t int, harmonicPart []float64) {
		slideMedian(L.row(t), 1, nb, medianHalf, keepPercussive)
		for k := range nb {
			h, p := math.Expm1(harmonicPart[k]), math.Expm1(percussivePart[k])
			m := 0.0
			if p+h > 0 {
				m = p * p / (p*p + margin*margin*h*h)
			}
			cur[k] = math.Log1p(math.Expm1(float64(L.v[t*nb+k])) * m)
			if t > 0 {
				env[t] += math.Max(0, cur[k]-prev[k])
			}
		}
		cur, prev = prev, cur
	})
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

func addDrums(steps []step, pk []bool) []step {
	var out []step
	t := 0
	for _, s := range steps {
		cur := t
		for i := (t + hopMS - 1) / hopMS; i < len(pk) && i*hopMS < t+s.ms; i++ {
			at := i * hopMS
			if !pk[i] {
				continue
			}
			const strikeAfterStartMS, strikeBeforeEndMS = 80, 60
			insideHeldNote := s.midi != Rest && at > t+strikeAfterStartMS && at < t+s.ms-strikeBeforeEndMS
			if insideHeldNote && at-drumStrikeGapMS > cur {
				out = append(out, step{s.midi, at - drumStrikeGapMS - cur}, step{Rest, drumStrikeGapMS})
				cur = at
			}
			insideRest := s.midi == Rest && at >= cur && at+drumTickMS < t+s.ms
			if insideRest {
				if at > cur {
					out = append(out, step{Rest, at - cur})
				}
				out = append(out, step{TickMIDI, drumTickMS})
				cur = at + drumTickMS
			}
		}
		if t+s.ms > cur {
			out = append(out, step{s.midi, t + s.ms - cur})
		}
		t += s.ms
	}
	return out
}

func iabs(x int) int { return max(x, -x) }

type grid[T float32 | float64] struct {
	v          []T
	rows, cols int
}

func newGrid[T float32 | float64](rows, cols int) grid[T] {
	return grid[T]{make([]T, rows*cols), rows, cols}
}
func (g grid[T]) row(i int) []T { return g.v[i*g.cols : (i+1)*g.cols] }

func (g grid[T]) sub(a, b int) grid[T] { return grid[T]{g.v[a*g.cols : b*g.cols], b - a, g.cols} }

func slideMedian[T float32 | float64](src []T, cols, count, half int, each func(i int, row []float64)) {
	w := 2*half + 1
	buf := make([]float64, cols*w+cols)
	wins, row := buf[:cols*w], buf[cols*w:]
	size := 0
	for j := range min(half, count) {
		for c := range cols {
			insertSorted(wins[c*w:c*w+size+1], float64(src[j*cols+c]))
		}
		size++
	}
	for i := range count {
		in, out := i+half < count, i-half-1 >= 0
		newRow, oldRow := src[min(i+half, count-1)*cols:][:cols], src[max(i-half-1, 0)*cols:][:cols]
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

func insertSorted(s []float64, v float64) {
	k, _ := slices.BinarySearch(s[:len(s)-1], v)
	copy(s[k+1:], s[k:len(s)-1])
	s[k] = v
}

func removeSorted(s []float64, old float64) {
	k, _ := slices.BinarySearch(s, old)
	copy(s[k:], s[k+1:])
}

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

func inBlocks(n int, worker func() func(from, to int)) {
	const framesPerBlock = 64
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), (n+framesPerBlock-1)/framesPerBlock) {
		wg.Go(func() {
			block := worker()
			for from := int(next.Add(framesPerBlock) - framesPerBlock); from < n; from = int(next.Add(framesPerBlock) - framesPerBlock) {
				block(from, min(from+framesPerBlock, n))
			}
		})
	}
	wg.Wait()
}

func windowed(frame []float64, samples []float32, start int, win []float64) {
	if inside := start >= 0 && start+len(frame) <= len(samples); inside {
		for j, v := range samples[start : start+len(frame)] {
			frame[j] = float64(v) * win[j]
		}
		return
	}
	for j := range frame {
		frame[j] = 0
		if k := start + j; k >= 0 && k < len(samples) {
			frame[j] = float64(samples[k]) * win[j]
		}
	}
}

func frameSample(i, rate int) int { return i * rate * hopMS / 1000 }

func largestPow2UpTo(limit int) int {
	p := 1
	for p*2 <= limit {
		p *= 2
	}
	return p
}

func hann(n int) []float64 {
	w := make([]float64, n)
	for i := range w {
		w[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
	}
	return w
}

func frameRMS(samples []float32, n, rate, width int) []float64 {
	rms := make([]float64, n)
	for i := range rms {
		c := frameSample(i, rate)
		e := 0.0
		for _, v := range samples[max(0, c-width/2):min(len(samples), c+width/2)] {
			e += float64(v) * float64(v)
		}
		rms[i] = math.Sqrt(e / float64(width))
	}
	return rms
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

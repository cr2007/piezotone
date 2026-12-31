package piezotone

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
)

// PCMOptions tunes [FromPCM]. Zero values use the defaults in brackets.
type PCMOptions struct {
	MinHz, MaxHz float64 // pitch search range [80, 5000]; a MaxHz of +Inf goes up to MIDI 127 (12.5 kHz)
	Voicing      float64 // a frame whose best pitch is less than this many times the mean is unvoiced; lower finds more notes [3]
	SilenceDB    float64 // a frame this far below the loudest frame is silent [-30]
	MinNoteMS    int     // shorter segments join the segment before them [60]
	Drums        bool    // strike held notes again on drum hits and put a tick on hits in rests
}

// check returns an error for an option that is NaN or has the wrong sign.
func (o PCMOptions) check() error {
	switch {
	case !(o.MinHz >= 0):
		return fmt.Errorf("piezotone: MinHz is %v; it must be > 0, or 0 for the default", o.MinHz)
	case !(o.MaxHz >= 0):
		return fmt.Errorf("piezotone: MaxHz is %v; it must be > 0, or 0 for the default", o.MaxHz)
	case !(o.Voicing >= 0):
		return fmt.Errorf("piezotone: Voicing is %v; it must be > 0, or 0 for the default", o.Voicing)
	case !(o.SilenceDB <= 0):
		return fmt.Errorf("piezotone: SilenceDB is %v; it must be < 0, or 0 for the default", o.SilenceDB)
	case o.MinNoteMS < 0:
		return fmt.Errorf("piezotone: MinNoteMS is %d; it must be > 0, or 0 for the default", o.MinNoteMS)
	}
	return nil
}

// hopMS is the time from one analysis frame to the next.
const hopMS = 10

// FromPCM finds the main melody of mono samples and cuts it into notes. For
// each 10 ms frame it sums the spectrum at the first partials of every
// semitone (harmonic summation, Klapuri, ISMIR 2006), then picks the
// smoothest strong path through the frames (Viterbi). This keeps the melody
// over a quieter backing chord or bass. It does not work for music in which
// no one voice is clearly the loudest. When it finds no pitched note, the
// error is a [*NoNotesError]. A sample that is NaN or infinite counts as 0.
// Audio longer than 30 min, or 30 min of 48 kHz samples at a higher rate,
// is an error. docs/adr/0003 gives the steps, their sources and the
// evidence.
func FromPCM(samples []float32, rate int, o PCMOptions) ([]Note, error) {
	// Step 1: Check the input and fill in the default options.
	const minRateForOneSamplePerHop = 1000 / hopMS
	if rate < minRateForOneSamplePerHop || rate > 1_000_000 {
		return nil, fmt.Errorf("piezotone: sample rate %d Hz is not in %d Hz to 1 MHz", rate, minRateForOneSamplePerHop)
	}
	if tooLong(len(samples), rate) {
		return nil, errTooLong
	}
	if err := o.check(); err != nil {
		return nil, err
	}
	o.MinHz = cmp.Or(o.MinHz, 80)
	o.MaxHz = cmp.Or(o.MaxHz, 5000)
	o.Voicing = cmp.Or(o.Voicing, 3)
	o.SilenceDB = cmp.Or(o.SilenceDB, -30)
	o.MinNoteMS = cmp.Or(o.MinNoteMS, 60)
	if len(samples) == 0 {
		return nil, &NoNotesError{PeakDB: math.Inf(-1), RMSDB: math.Inf(-1), Voicing: o.Voicing}
	}

	// Step 2: Find the semitone range, the frame size and the frame count.
	lo := int(min(128, max(1, math.Ceil(midiOf(o.MinHz)))))
	hi := int(min(127, max(0, math.Floor(midiOf(o.MaxHz)))))
	if lo > hi || MIDIHz(lo) >= float64(rate)/2 {
		return nil, errors.New("piezotone: the pitch range is empty at this sample rate")
	}
	size := largestPow2UpTo(rate / 10)
	n := int((int64(len(samples))*1000 + int64(rate)*hopMS - 1) / (int64(rate) * hopMS))

	// Step 3: Set each sample that is NaN or infinite to 0.
	notFinite := func(v float32) bool { return math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) }
	if slices.ContainsFunc(samples, notFinite) {
		samples = slices.Clone(samples)
		for i, v := range samples {
			if notFinite(v) {
				samples[i] = 0
			}
		}
	}

	// Step 4: Find the silence floor from the RMS of each frame.
	rms := frameRMS(samples, n, rate, rate*25/1000)
	peak := slices.Max(rms)
	floor := peak * math.Pow(10, o.SilenceDB/20)

	// Step 5: Find the salience of each frame in parallel blocks.
	nc := hi - lo + 1
	win := hann(size)
	noNotes := &NoNotesError{Seconds: float64(len(samples)) / float64(rate), Frames: n, Voicing: o.Voicing}
	sal, odd, frameBest := newGrid[float64](n, nc), newGrid[float64](n, nc), make([]float64, n)
	voiced := make([]bool, n)
	var mu sync.Mutex
	plan, gain := newMagFFT(size), equalLoudness(size, rate)
	inBlocks(n, func() func(from, to int) {
		spec := plan.withBuffer()
		frame := make([]float64, size)
		mag := make([]float64, size/2)
		return func(from, to int) {
			framesVoiced, bestContrast := 0, 0.0
			for i := from; i < to; i++ {
				// Step 5.1: Find the salience of each semitone in a loud frame.
				silent := rms[i] <= floor || peak == 0
				if silent {
					continue
				}
				windowed(frame, samples, frameSample(i, rate)-size/2, win)
				best, contrast := harmonicSalience(spec, gain, frame, mag, sal.row(i), odd.row(i), lo, rate)
				noPartialInRange := best == 0
				if noPartialInRange {
					continue
				}
				// Step 5.2: Keep the best salience of a voiced frame.
				bestContrast = max(bestContrast, contrast)
				if contrast < o.Voicing {
					continue
				}
				framesVoiced++
				voiced[i], frameBest[i] = true, best
			}
			// Step 5.3: Add the counts of the block to the error.
			mu.Lock()
			noNotes.Voiced += framesVoiced
			noNotes.BestContrast = max(noNotes.BestContrast, bestContrast)
			mu.Unlock()
		}
	})

	// Step 6: Mask subharmonics, then find the best path per voiced run.
	maskSubharmonics(sal, odd)
	eachFrame(n, func(i int) {
		if voiced[i] {
			logSalience(sal.row(i), frameBest[i])
		}
	})
	midiPerFrame := slices.Repeat([]int{Rest}, n)
	for _, run := range voicedRuns(voiced) {
		for k, c := range viterbi(grid[float64]{sal.v[run[0]*nc : run[1]*nc], run[1] - run[0], nc}) {
			midiPerFrame[run[0]+k] = lo + c
		}
	}
	// Step 7: Cut the frame pitches into notes and fix their starts.
	minF := max(1, o.MinNoteMS/hopMS)
	steps := segment(median(midiPerFrame, 5), minF)
	L := shortLogSpec(samples, n, rate)
	onsets, attacks := onsetPeaks(L)
	steps = joinVibrato(steps, onsets)
	steps = splitRepeats(steps, L, rate, minF)
	steps = absorbScoops(steps)
	steps = snapStarts(steps, onsets, attacks, minF)
	steps = fixSpikes(steps)
	steps = dropNoiseNotes(steps, rms, L)
	// Step 8: With no pitched note, give the loudness in the error.
	if !slices.ContainsFunc(steps, func(s step) bool { return s.midi != Rest }) {
		var energy, peakSample float64
		for _, v := range samples {
			energy += float64(v) * float64(v)
			peakSample = max(peakSample, math.Abs(float64(v)))
		}
		noNotes.RMSDB = 20 * math.Log10(math.Sqrt(energy/float64(len(samples))))
		noNotes.PeakDB = 20 * math.Log10(peakSample)
		return nil, noNotes
	}
	// Step 9: Strike notes again and add ticks on drum hits.
	if o.Drums {
		steps = addDrums(steps, drumOnsets(L))
	}
	return timed(steps), nil
}

// NoNotesError tells why [FromPCM] found no note.
type NoNotesError struct {
	Seconds       float64 // length of the audio
	PeakDB, RMSDB float64 // loudness in dBFS
	Frames        int     // 10 ms analysis frames
	Voiced        int     // frames with a pitch
	BestContrast  float64 // highest ratio of best pitch to mean pitch of all frames that are not silent; 0 if no such frame has a partial in the pitch range
	Voicing       float64 // voicing threshold in use
}

// Error returns the length, loudness, voiced frames and best contrast of
// the audio in one message.
func (e *NoNotesError) Error() string {
	pct := 0.0
	if e.Frames > 0 {
		pct = 100 * float64(e.Voiced) / float64(e.Frames)
	}
	return fmt.Sprintf("piezotone: found no notes in %.1f s of audio: peak %.1f dBFS, RMS %.1f dBFS, %.0f%% voiced frames, best pitch contrast %.1f (voicing %.1f)",
		e.Seconds, e.PeakDB, e.RMSDB, pct, e.BestContrast, e.Voicing)
}

// inBlocks calls a block function on frames 0 to n-1 in blocks of 64
// frames, on up to GOMAXPROCS goroutines. Each goroutine gets its own
// block function from worker, so that it can keep its own buffers.
// inBlocks returns when all blocks are done.
func inBlocks(n int, worker func() func(from, to int)) {
	const framesPerBlock = 64
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), (n+framesPerBlock-1)/framesPerBlock) {
		wg.Go(func() {
			block := worker()
			for {
				from := int(next.Add(framesPerBlock) - framesPerBlock)
				if from >= n {
					return
				}
				block(from, min(from+framesPerBlock, n))
			}
		})
	}
	wg.Wait()
}

// eachFrame calls f for each frame from 0 to n-1, in the blocks of
// [inBlocks]. It returns when all calls are done.
func eachFrame(n int, f func(i int)) {
	inBlocks(n, func() func(from, to int) {
		return func(from, to int) {
			for i := from; i < to; i++ {
				f(i)
			}
		}
	})
}

// frameRMS returns the RMS of each of the n frames over width samples
// centered on the frame start. A sample outside the audio counts as 0.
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

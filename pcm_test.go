package piezotone

import (
	"errors"
	"math"
	"math/cmplx"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type tone struct {
	midi float64
	ms   int
}

func refNotes(t *testing.T) []tone {
	t.Helper()
	return []tone{{69, 300}, {72, 250}, {76, 250}, {Rest, 150}, {81, 400}, {79, 200}, {77.5, 200},
		{76, 300}, {Rest, 200}, {74, 250}, {77, 250}, {83, 300}, {84, 350}, {Rest, 100}, {84, 250},
		{100, 200}, {103, 250}, {Rest, 120}, {81, 500}}
}

func synth(tones []tone, rate int, square bool) []float32 {
	var out []float32
	phase := 0.0
	for _, n := range tones {
		for range n.ms * rate / 1000 {
			v := 0.0
			if n.midi != Rest {
				phase += 2 * math.Pi * 440 * math.Pow(2, (n.midi-69)/12) / float64(rate)
				v = 0.5 * math.Sin(phase)
				if square {
					v = 0.5 * math.Copysign(1, v)
				}
			}
			out = append(out, float32(v))
		}
	}
	return out
}

func fMeasure(ref []tone, est []Note) (p, r, f float64) {
	type on struct {
		t    int
		midi float64
	}
	var ro, eo []on
	t := 0
	for _, n := range ref {
		if n.midi != Rest {
			ro = append(ro, on{t, n.midi})
		}
		t += n.ms
	}
	firstNoteMS := 0
	for _, n := range est {
		if n.MIDI != Rest {
			if len(eo) == 0 {
				firstNoteMS = int(n.Start / time.Millisecond)
			}
			eo = append(eo, on{int(n.Start/time.Millisecond) - firstNoteMS, float64(n.MIDI)})
		}
	}
	refOfEst := make([]int, len(eo))
	for j := range refOfEst {
		refOfEst[j] = -1
	}
	var augment func(i int, seen []bool) bool
	augment = func(i int, seen []bool) bool {
		for j, b := range eo {
			if seen[j] || abs(ro[i].t-b.t) > 50 || math.Abs(ro[i].midi-b.midi) > 0.5 {
				continue
			}
			seen[j] = true
			if refOfEst[j] < 0 || augment(refOfEst[j], seen) {
				refOfEst[j] = i
				return true
			}
		}
		return false
	}
	match := 0
	for i := range ro {
		if augment(i, make([]bool, len(eo))) {
			match++
		}
	}
	if match == 0 {
		return 0, 0, 0
	}
	p, r = float64(match)/float64(len(eo)), float64(match)/float64(len(ro))
	return p, r, 2 * p * r / (p + r)
}

func abs(x int) int { return max(x, -x) }

func TestFromPCMSynthetic(t *testing.T) {
	ref := refNotes(t)
	for _, rate := range []int{44100, 48000} {
		for _, square := range []bool{false, true} {
			wave := map[bool]string{false: "sine", true: "square"}[square]
			t.Run(wave+"/"+strconv.Itoa(rate), func(t *testing.T) {
				samples, gotRate, err := Decode(writeWAV(synth(ref, rate, square), rate, 1, 16, waveFormatPCM, false))
				if err != nil || gotRate != rate {
					t.Fatalf("Decode: %d Hz, %v", gotRate, err)
				}
				checkTranscription(t, ref, samples, rate)
			})
		}
	}
}

func checkTranscription(t *testing.T, ref []tone, samples []float32, rate int) {
	t.Helper()
	notes, err := FromPCM(samples, rate, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	checkTimes(t, notes)
	p, r, f := fMeasure(ref, notes)
	t.Logf("P %.3f R %.3f F %.3f\n%v", p, r, f, notes)
	if f < 1 {
		t.Errorf("F-measure %.3f, want 1", f)
	}
}

func checkTimes(t *testing.T, notes []Note) {
	t.Helper()
	var end time.Duration
	for i, n := range notes {
		if n.Start != end || n.Duration <= 0 {
			t.Errorf("note %d = %+v, want start %v and a positive duration", i, n, end)
		}
		end = n.Start + n.Duration
	}
}

func TestFromPCMSilence(t *testing.T) {
	_, err := FromPCM(make([]float32, 44100), 44100, PCMOptions{})
	var nn *NoNotesError
	if !errors.As(err, &nn) || nn.Voiced != 0 || nn.Seconds != 1 {
		t.Errorf("silence: %v", err)
	}
}

func TestFromPCMEmpty(t *testing.T) {
	_, err := FromPCM(nil, 44100, PCMOptions{})
	var nn *NoNotesError
	if !errors.As(err, &nn) || nn.Frames != 0 {
		t.Errorf("empty: %v", err)
	}
}

func TestFromPCMNoiseGivesNoNotesError(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	s := make([]float32, 2*44100)
	for i := range s {
		s[i] = float32(rng.Float64() - 0.5)
	}
	_, err := FromPCM(s, 44100, PCMOptions{})
	var nn *NoNotesError
	if !errors.As(err, &nn) {
		t.Fatalf("noise: %v", err)
	}
	t.Log(err)
	if nn.Seconds != 2 || nn.Frames == 0 || nn.BestContrast >= nn.Voicing || nn.RMSDB > -10 || nn.RMSDB < -12 {
		t.Errorf("noise: %+v", nn)
	}
}

func TestFromPCMLowVoiceKeepsItsPitch(t *testing.T) {
	low := []tone{{45, 400}, {49, 400}, {57, 400}}
	notes, err := FromPCM(synth(low, 44100, false), 44100, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, f := fMeasure(low, notes); f < 1 {
		t.Errorf("FromPCM = %v, want %v", notes, low)
	}
}

func TestMIDIHz(t *testing.T) {
	if MIDIHz(69) != 440 || MIDIHz(81) != 880 || MIDIHz(57) != 220 {
		t.Error("A4 is not 440 Hz, or an octave is not 2 times the frequency")
	}
}

func ringtone(melody []tone, rate int) []float32 {
	var out []float32
	phase := 0.0
	for _, n := range melody {
		for range n.ms * rate / 1000 {
			v := 0.0
			if n.midi != Rest {
				phase += 2 * math.Pi * 440 * math.Pow(2, (n.midi-69)/12) / float64(rate)
				v = 0.15*math.Sin(phase) + 0.1*math.Sin(2*phase) + 0.25*math.Sin(3*phase)
			}
			out = append(out, float32(v))
		}
	}
	const dSharp3Hz, aSharp3Hz = 155.56, 233.08
	for i := range out {
		t := float64(i) / float64(rate)
		out[i] += float32(0.12*math.Sin(2*math.Pi*dSharp3Hz*t) + 0.08*math.Sin(2*math.Pi*aSharp3Hz*t))
	}
	return out
}

func TestFromPCMRingtoneOverChord(t *testing.T) {
	melody := []tone{{65, 200}, {67, 200}, {68, 350}, {70, 250}, {68, 200}, {67, 200}, {68, 350},
		{67, 200}, {65, 350}, {63, 400}, {65, 200}, {67, 500}}
	notes, err := FromPCM(ringtone(melody, 44100), 44100, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	checkTimes(t, notes)
	p, r, f := fMeasure(melody, notes)
	t.Logf("P %.3f R %.3f F %.3f\n%v", p, r, f, notes)
	if f < 1 {
		t.Errorf("F-measure %.3f, want 1", f)
	}
}

func TestFromPCMOneNonFiniteSample(t *testing.T) {
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		s := synth([]tone{{69, 1000}}, 44100, false)
		s[100] = float32(bad)
		notes, err := FromPCM(s, 44100, PCMOptions{})
		if err != nil || pitched(notes) != 1 || notes[0].MIDI != 69 {
			t.Errorf("sample %v: %s, %v", bad, short(notes), err)
		}
	}
}

func TestFromPCMHugeRate(t *testing.T) {
	if _, err := FromPCM(make([]float32, 100), 1<<31, PCMOptions{}); err == nil || !strings.Contains(err.Error(), "sample rate") {
		t.Errorf("rate 2^31: %v", err)
	}
}

func TestFromPCMRateBelow100HzIsAnError(t *testing.T) {
	_, err := FromPCM(make([]float32, 100), 50, PCMOptions{MinHz: 5, MaxHz: 20})
	if err == nil || !strings.Contains(err.Error(), "sample rate") {
		t.Errorf("rate 50 Hz, 10 ms is 0 samples: %v", err)
	}
}

func TestFromPCMContrastIsZeroWithNoPartialInRange(t *testing.T) {
	_, err := FromPCM(synth([]tone{{69 + 12*math.Log2(4000.0/440), 500}}, 44100, false), 44100, PCMOptions{MaxHz: 200})
	var nn *NoNotesError
	if !errors.As(err, &nn) || nn.BestContrast != 0 {
		t.Errorf("err %v", err)
	}
}

func TestFromPCMNotesStopAtMIDI127(t *testing.T) {
	notes, err := FromPCM(synth([]tone{{69 + 12*math.Log2(15000.0/440), 500}}, 44100, false), 44100, PCMOptions{MaxHz: 20000})
	var nn *NoNotesError
	if err != nil && !errors.As(err, &nn) {
		t.Fatal(err)
	}
	for _, n := range notes {
		if n.MIDI > 127 {
			t.Errorf("FromPCM = %s: MIDI %d", short(notes), n.MIDI)
		}
	}
}

func BenchmarkFromPCM(b *testing.B) {
	var melody []tone
	for len(melody) < 100 {
		melody = append(melody, tone{65, 200}, tone{67, 200}, tone{68, 350}, tone{Rest, 150}, tone{70, 250}, tone{63, 400})
	}
	s := ringtone(melody, 44100)
	for _, drums := range []bool{false, true} {
		b.Run("drums="+strconv.FormatBool(drums), func(b *testing.B) {
			for b.Loop() {
				if _, err := FromPCM(s, 44100, PCMOptions{Drums: drums}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestMagFFTMatchesDFT(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, n := range []int{2, 8, 1024} {
		x := make([]float64, n)
		for i := range x {
			x[i] = rng.Float64() - 0.5
		}
		mag := make([]float64, n/2)
		newMagFFT(n).run(x, mag)
		for k := range mag {
			var re, im float64
			for j, v := range x {
				s, c := math.Sincos(-2 * math.Pi * float64(j*k) / float64(n))
				re, im = re+v*c, im+v*s
			}
			if want := math.Hypot(re, im); math.Abs(mag[k]-want) > 1e-9*max(1, want) {
				t.Errorf("n %d, bin %d: %g, want %g", n, k, mag[k], want)
			}
		}
	}
}

func TestFMeasureFindsTheMaximumMatchingAsMirEval(t *testing.T) {
	ref := []tone{{Rest, 40}, {69, 60}, {69, 100}}
	est := []Note{
		{MIDI: 69, Start: 0, Duration: 60 * time.Millisecond},
		{MIDI: 69, Start: 60 * time.Millisecond, Duration: 100 * time.Millisecond},
	}
	if p, r, f := fMeasure(ref, est); f != 1 {
		t.Errorf("onsets 40 and 100 ms against 0 and 60 ms: P %.2f R %.2f F %.2f, want F 1 (each pair is within 50 ms)", p, r, f)
	}
}

func fftByStridedTwiddles(x, twOfDoubleSize []complex128) {
	n := len(x)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j |= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		step := 2 * n / size
		for start := 0; start < n; start += size {
			for k := range size / 2 {
				a, b := x[start+k], x[start+k+size/2]*twOfDoubleSize[k*step]
				x[start+k], x[start+k+size/2] = a+b, a-b
			}
		}
	}
}

func TestFFTMatchesStridedTwiddles(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for _, n := range []int{2, 4, 8, 1024, 4096} {
		f := newMagFFT(n)
		got := make([]complex128, n/2)
		for i := range got {
			got[i] = complex(rng.NormFloat64(), rng.NormFloat64())
		}
		want := slices.Clone(got)
		fft(got, f.swaps, f.stageTw)
		tw := make([]complex128, n/2)
		for k := range tw {
			tw[k] = cmplx.Exp(complex(0, -2*math.Pi*float64(k)/float64(n)))
		}
		fftByStridedTwiddles(want, tw)
		for i := range got {
			if math.Float64bits(real(got[i])) != math.Float64bits(real(want[i])) || math.Float64bits(imag(got[i])) != math.Float64bits(imag(want[i])) {
				t.Fatalf("n %d, bin %d: got %v, want %v", n, i, got[i], want[i])
			}
		}
	}
}

func TestFromPCMLongerThan30MinIsAnError(t *testing.T) {
	const rate = 1000
	if _, err := FromPCM(make([]float32, 30*60*rate+1), rate, PCMOptions{}); !errors.Is(err, errTooLong) {
		t.Errorf("30 min and 1 sample: %v, want errTooLong", err)
	}
}

func TestFromPCMQuieterChordKeepsTheMelody(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	const rate = 44100
	sum := 0.0
	const trials = 20
	for trial := range trials {
		var melody []tone
		for len(melody) < 8 {
			m := float64(64 + r.IntN(20))
			if len(melody) > 0 && melody[len(melody)-1].midi == m {
				continue
			}
			melody = append(melody, tone{m, 250 + 50*r.IntN(6)})
		}
		s := synth(melody, rate, true)
		root := 40 + r.IntN(12)
		for _, k := range []int{root, root + 4, root + 7} {
			hz := MIDIHz(k)
			for i := range s {
				s[i] += float32(0.12 * math.Sin(2*math.Pi*hz*float64(i)/rate))
			}
		}
		notes, err := FromPCM(s, rate, PCMOptions{})
		if err != nil {
			t.Fatal(err)
		}
		_, _, f := fMeasure(melody, notes)
		t.Logf("trial %d: F %.2f", trial, f)
		sum += f
	}
	if mean := sum / trials; mean < 0.95 {
		t.Errorf("mean F-measure %.3f over %d melodies over a chord 12 dB lower, want 0.95 or more", mean, trials)
	}
}

func TestFromPCMMoreThan30MinAt48kHzIsAnError(t *testing.T) {
	const rate = 96000
	if _, err := FromPCM(make([]float32, 30*60*48000+1), rate, PCMOptions{}); !errors.Is(err, errTooLong) {
		t.Errorf("15 min at 96 kHz: %v, want errTooLong: memory grows with the samples, not with the minutes", err)
	}
}

func viterbiQuadratic(frames grid[float64]) []int {
	nc := frames.cols
	score := slices.Clone(frames.row(0))
	next := make([]float64, nc)
	bestPrev := make([]uint8, frames.rows*nc)
	for t := 1; t < frames.rows; t++ {
		row := frames.row(t)
		for c := range nc {
			best, arg := math.Inf(-1), 0
			for p := range nc {
				if s := score[p] - jumpCostPerSemitone*math.Abs(float64(c-p)); s > best {
					best, arg = s, p
				}
			}
			next[c], bestPrev[t*nc+c] = best+row[c], uint8(arg)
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

func pathScore(g grid[float64], path []int) float64 {
	s := g.row(0)[path[0]]
	for i := 1; i < len(path); i++ {
		s += g.row(i)[path[i]] - jumpCostPerSemitone*math.Abs(float64(path[i]-path[i-1]))
	}
	return s
}

func TestViterbiFindsAPathAsGoodAsTheQuadraticSearch(t *testing.T) {
	r := rand.New(rand.NewPCG(17, 18))
	for trial := range 3000 {
		g := newGrid[float64](1+r.IntN(40), 1+r.IntN(80))
		levels := []int{3, 20, 1 << 20}[trial%3]
		for i := range g.v {
			g.v[i] = -float64(r.IntN(levels)) / 8
		}
		got, want := viterbi(g), viterbiQuadratic(g)
		if d := math.Abs(pathScore(g, got) - pathScore(g, want)); d > 1e-9 {
			t.Fatalf("trial %d: path score %g, the quadratic search %g", trial, pathScore(g, got), pathScore(g, want))
		}
		if noTies := levels == 1<<20; noTies && !slices.Equal(got, want) {
			t.Fatalf("trial %d, %d x %d grid with no ties: path %v, want %v", trial, g.rows, g.cols, got, want)
		}
	}
}

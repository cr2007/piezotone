package piezotone

import (
	"errors"
	"maps"
	"math"
	"math/rand/v2"
	"runtime"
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
		phaseStep := 2 * math.Pi * 440 * math.Pow(2, (n.midi-69)/12) / float64(rate)
		for range int(int64(n.ms) * int64(rate) / 1000) {
			v := 0.0
			if n.midi != Rest {
				phase += phaseStep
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

func TestFromPCMFindsEveryNoteOfASineOrSquareMelody(t *testing.T) {
	t.Parallel()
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

func TestFromPCMSilenceGivesNoNotesError(t *testing.T) {
	for _, c := range []struct{ samples, frames int }{{0, 0}, {44100, 100}, {44101, 101}} {
		_, err := FromPCM(make([]float32, c.samples), 44100, PCMOptions{})
		var nn *NoNotesError
		if !errors.As(err, &nn) || nn.Voiced != 0 || nn.Seconds != float64(c.samples)/44100 {
			t.Errorf("%d samples of silence: %v", c.samples, err)
			continue
		}
		if nn.Frames != c.frames {
			t.Errorf("%d samples: %d frames, want %d: each 10 ms that starts gets a frame", c.samples, nn.Frames, c.frames)
		}
		if nn.PeakDB != math.Inf(-1) || nn.RMSDB != math.Inf(-1) || !strings.Contains(err.Error(), " 0% voiced") {
			t.Errorf("%d samples of silence: %v, want -Inf dBFS and 0%% voiced", c.samples, err)
		}
	}
}

func TestNoNotesErrorGivesThePercentOfVoicedFrames(t *testing.T) {
	if msg := (&NoNotesError{Frames: 8, Voiced: 2}).Error(); !strings.Contains(msg, " 25% voiced") {
		t.Errorf("2 of 8 frames voiced: %q, want 25%%", msg)
	}
}

func TestFromPCMRateIsFrom100HzTo1MHz(t *testing.T) {
	for _, c := range []struct {
		name         string
		rate         int
		minHz, maxHz float64
		want         string
	}{
		{"100 Hz", 100, 5, 20, "found no notes"},
		{"1 MHz", 1_000_000, 0, 0, "found no notes"},
		{"50 Hz, where 10 ms is 0 samples", 50, 5, 20, "sample rate"},
		{"2^31-1 Hz", math.MaxInt32, 0, 0, "sample rate"},
	} {
		_, err := FromPCM(make([]float32, 100), c.rate, PCMOptions{MinHz: c.minHz, MaxHz: c.maxHz})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("100 samples of 0 at %s: %v, want an error with %q", c.name, err, c.want)
		}
	}
}

func TestFromPCMPitchRangeIsEmpty(t *testing.T) {
	for _, c := range []struct {
		name string
		rate int
		o    PCMOptions
	}{
		{"MinHz above MaxHz", 44100, PCMOptions{MinHz: 1000, MaxHz: 500}},
		{"lowest pitch at the Nyquist frequency", 880, PCMOptions{MinHz: 440}},
	} {
		if _, err := FromPCM(make([]float32, 880), c.rate, c.o); err == nil || !strings.Contains(err.Error(), "pitch range is empty") {
			t.Errorf("%s: %v, want an empty pitch range", c.name, err)
		}
	}
}

func TestFromPCMRefusesOptionsWithNoMeaning(t *testing.T) {
	a4 := synth([]tone{{69, 500}}, 44100, false)
	nan := math.NaN()
	for _, o := range []PCMOptions{
		{MinHz: nan}, {MinHz: -1}, {MaxHz: nan}, {MaxHz: -1}, {Voicing: nan}, {Voicing: -1}, {SilenceDB: nan}, {SilenceDB: 1}, {MinNoteMS: -1},
	} {
		if notes, err := FromPCM(a4, 44100, o); err == nil || !strings.Contains(err.Error(), "must be") {
			t.Errorf("%+v: %s, %v; want an error that gives the limits", o, short(notes), err)
		}
	}
}

func TestFromPCMInfiniteOptionsMeanTheSameOnEachPlatform(t *testing.T) {
	a4 := synth([]tone{{69, 500}}, 44100, false)
	inf := math.Inf(1)
	for _, c := range []struct {
		name    string
		o       PCMOptions
		wantErr string
	}{
		{"MaxHz +Inf is no upper limit", PCMOptions{MaxHz: inf}, ""},
		{"the smallest MinHz is no lower limit", PCMOptions{MinHz: math.SmallestNonzeroFloat64}, ""},
		{"SilenceDB -Inf is no silence limit", PCMOptions{SilenceDB: -inf}, ""},
		{"MinHz +Inf leaves no pitch", PCMOptions{MinHz: inf}, "pitch range is empty"},
		{"the smallest MaxHz leaves no pitch", PCMOptions{MaxHz: math.SmallestNonzeroFloat64}, "pitch range is empty"},
	} {
		notes, err := FromPCM(a4, 44100, c.o)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s: %s, %v; want an error with %q", c.name, short(notes), err, c.wantErr)
			}
		} else if err != nil || pitched(notes) != 1 || notes[0].MIDI != 69 {
			t.Errorf("%s: %s, %v; want only A4", c.name, short(notes), err)
		}
	}
}

func TestFromPCMPitchRangeIncludesMinHzAndMaxHz(t *testing.T) {
	for _, c := range []struct {
		name string
		o    PCMOptions
	}{
		{"MinHz = MaxHz = 440, Voicing 1: the range has 1 semitone, and a contrast equal to Voicing is voiced", PCMOptions{MinHz: 440, MaxHz: 440, Voicing: 1}},
		{"MinHz at A4", PCMOptions{MinHz: MIDIHz(69)}},
	} {
		notes, err := FromPCM(synth([]tone{{69, 500}}, 44100, false), 44100, c.o)
		if err != nil || pitched(notes) != 1 || notes[0].MIDI != 69 {
			t.Errorf("A4, %s: %s, %v; want only A4", c.name, short(notes), err)
		}
	}
}

func TestFromPCMNote40DBBelowTheLoudestIsSilent(t *testing.T) {
	s := synth([]tone{{69, 500}, {72, 500}}, 44100, false)
	for i := len(s) / 2; i < len(s); i++ {
		s[i] *= 0.01
	}
	notes, err := FromPCM(s, 44100, PCMOptions{})
	if err != nil || pitched(notes) != 1 || notes[0].MIDI != 69 {
		t.Errorf("A4, then C5 40 dB lower: %s, %v; want only A4 (SilenceDB -30)", short(notes), err)
	}
}

func TestFromPCMFramesWithNoPitchDoNotHideTheNoteAfterThem(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	noise := make([]float32, 44100/5)
	for i := range noise {
		noise[i] = float32(rng.Float64() - 0.5)
	}
	for _, c := range []struct {
		name   string
		before []float32
		o      PCMOptions
	}{
		{"noise", noise, PCMOptions{}},
		{"a 6 kHz tone above MaxHz", synth([]tone{{69 + 12*math.Log2(6000.0/440), 200}}, 44100, false), PCMOptions{MaxHz: 500}},
	} {
		notes, err := FromPCM(slices.Concat(c.before, synth([]tone{{69, 300}}, 44100, false)), 44100, c.o)
		if err != nil || pitched(notes) != 1 || notes[len(notes)-1].MIDI != 69 {
			t.Errorf("200 ms of %s, then A4: %s, %v; want A4", c.name, short(notes), err)
		}
	}
}

func TestFromPCMQuietAudioKeepsItsMelody(t *testing.T) {
	ref := refNotes(t)
	s := synth(ref, 44100, false)
	for i := range s {
		s[i] *= 0x1p-30
	}
	checkTranscription(t, ref, s, 44100)
}

func TestFromPCMNoiseGivesNoNotesError(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	s := make([]float32, 2*44100)
	for i := range s {
		s[i] = float32(rng.Float64() - 0.5)
	}
	for name, o := range map[string]PCMOptions{"no drums": {}, "drum ticks are not pitched notes": {Drums: true}} {
		t.Run(name, func(t *testing.T) {
			_, err := FromPCM(s, 44100, o)
			var nn *NoNotesError
			if !errors.As(err, &nn) {
				t.Fatalf("noise: %v", err)
			}
			t.Log(err)
			if nn.Seconds != 2 || nn.Frames == 0 || nn.BestContrast >= nn.Voicing || nn.RMSDB > -10 || nn.RMSDB < -12 {
				t.Errorf("noise: %+v", nn)
			}
		})
	}
}

func TestFromPCMLowVoiceKeepsItsPitch(t *testing.T) {
	low := []tone{{40, 400}, {45, 400}, {49, 400}, {57, 400}}
	notes, err := FromPCM(synth(low, 44100, false), 44100, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, f := fMeasure(low, notes); f < 1 {
		t.Errorf("FromPCM = %v, want %v", notes, low)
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

func TestFromPCMFindsARingtoneOverAChord(t *testing.T) {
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

func TestFromPCMTakesANonFiniteSampleAsZero(t *testing.T) {
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		for _, at := range []int{0, 100, 44099} {
			s := synth([]tone{{69, 1000}}, 44100, false)
			s[at] = float32(bad)
			notes, err := FromPCM(s, 44100, PCMOptions{})
			if err != nil || pitched(notes) != 1 || notes[0].MIDI != 69 {
				t.Errorf("sample %d is %v: %s, %v", at, bad, short(notes), err)
			}
		}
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

func TestFromPCMLongerThan30MinIsAnError(t *testing.T) {
	for _, c := range []struct {
		name          string
		rate, samples int
	}{
		{"30 min and 1 sample at 1 kHz", 1000, 30*60*1000 + 1},
		{"15 min at 96 kHz, as many samples as 30 min at 48 kHz: memory grows with the samples, not with the minutes", 96000, 30*60*48000 + 1},
	} {
		if _, err := FromPCM(make([]float32, c.samples), c.rate, PCMOptions{}); !errors.Is(err, errTooLong) {
			t.Errorf("%s: %v, want errTooLong", c.name, err)
		}
	}
}

func TestFromPCMOneMinuteGivesAOneMinuteMelody(t *testing.T) {
	t.Parallel()
	notes, err := FromPCM(synth([]tone{{69, 60000}}, 44100, false), 44100, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if last := notes[len(notes)-1]; last.Start+last.Duration != time.Minute {
		t.Errorf("melody %s ends at %v; want 1m0s: sample times must not overflow a 32-bit int after about 48 s", short(notes), last.Start+last.Duration)
	}
}

func TestFromPCMQuieterChordKeepsTheMelody(t *testing.T) {
	t.Parallel()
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

func voice(tones []tone, rate int, scoop bool) []float32 {
	var out []float32
	phase := 0.0
	for _, n := range tones {
		k := n.ms * rate / 1000
		for i := range k {
			v := 0.0
			const soundingPercent, scoopSemitones, scoopSeconds = 95, 1.2, 0.07
			if n.midi != Rest && i < k*soundingPercent/100 {
				m := n.midi
				if t := float64(i) / float64(rate); scoop && t < scoopSeconds {
					m -= scoopSemitones * (1 - t/scoopSeconds)
				}
				phase += 2 * math.Pi * 440 * math.Pow(2, (m-69)/12) / float64(rate)
				for h, a := range []float64{1, 0.5, 0.35, 0.25, 0.15} {
					v += 0.12 * a * math.Sin(float64(h+1)*phase)
				}
			}
			out = append(out, float32(v))
		}
	}
	return out
}

func clicks(s []float32, rate int, at []float64, amp float64) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, a := range at {
		i0 := int(a * float64(rate))
		for j := range rate / 50 {
			if i0+j < len(s) {
				s[i0+j] += float32(amp * math.Exp(-float64(j)/float64(rate/200)) * (2*rng.Float64() - 1))
			}
		}
	}
}

func onsetErrors(ref []tone, est []Note) []int {
	const noMatchMS = 1000
	var errs []int
	t := 0
	for _, r := range ref {
		if r.midi != Rest {
			best := noMatchMS
			for _, e := range est {
				if e.MIDI != Rest && math.Abs(float64(e.MIDI)-r.midi) <= 0.5 {
					best = min(best, abs(int(e.Start/time.Millisecond)-t))
				}
			}
			errs = append(errs, best)
		}
		t += r.ms
	}
	return errs
}

func pitched(notes []Note) int {
	return len(notes) - len(slices.DeleteFunc(slices.Clone(notes), func(n Note) bool { return n.MIDI != Rest }))
}

func TestFromPCMScoopedNoteStartsAtItsAttack(t *testing.T) {
	ref := []tone{{Rest, 200}, {67, 450}, {71, 450}, {69, 450}, {67, 600}, {64, 450}, {62, 450}, {67, 700}}
	notes, err := FromPCM(voice(ref, 44100, true), 44100, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	errs := onsetErrors(ref, notes)
	t.Logf("onset errors %v ms\n%v", errs, notes)
	if slices.Max(errs) > 30 {
		t.Errorf("onset errors %v ms, want all within 30 ms", errs)
	}
}

func TestFromPCMRepeatedNotesWithHiHatsOffBeat(t *testing.T) {
	b := 545
	ref := []tone{{Rest, 200}, {72, b}, {72, b}, {79, b}, {79, b}, {81, b}, {81, b}, {79, 2 * b}}
	s := voice(ref, 44100, false)
	var hats []float64
	for t := 0.2 + float64(b)/2000; t < 4.5; t += float64(b) / 1000 {
		hats = append(hats, t)
	}
	clicks(s, 44100, hats, 0.08)
	notes, err := FromPCM(s, 44100, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	errs := onsetErrors(ref, notes)
	t.Logf("onset errors %v ms\n%v", errs, notes)
	if n := pitched(notes); n != 7 || slices.Max(errs) > 30 {
		t.Errorf("%d notes with onset errors %v ms, want 7 notes within 30 ms", n, errs)
	}
}

func TestFromPCMDrumsStrikeNotesAgainAndTickInRests(t *testing.T) {
	ref := []tone{{Rest, 200}, {69, 1200}, {Rest, 800}}
	s := voice(ref, 44100, false)
	clicks(s, 44100, []float64{0.5, 0.8, 1.1, 1.6, 1.8}, 0.3)

	plain, err := FromPCM(s, 44100, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if n := pitched(plain); n != 1 {
		t.Errorf("without Drums: %d pitched notes, want 1\n%v", n, plain)
	}

	notes, err := FromPCM(s, 44100, PCMOptions{Drums: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%v", notes)
	var strikes, ticks []int
	for _, n := range notes {
		ms := int(n.Start / time.Millisecond)
		switch n.MIDI {
		case 69:
			strikes = append(strikes, ms)
		case TickMIDI:
			ticks = append(ticks, ms)
		}
	}
	near := func(got []int, want []int) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if abs(got[i]-want[i]) > 30 {
				return false
			}
		}
		return true
	}
	if !near(strikes, []int{200, 500, 800, 1100}) || !near(ticks, []int{1600, 1800}) {
		t.Errorf("A4 strikes at %v ms (want 200 500 800 1100), ticks at %v ms (want 1600 1800)", strikes, ticks)
	}
	checkTimes(t, notes)
}

func TestFromPCMGivesTheSameNotesWithOneOrEightWorkers(t *testing.T) {
	s := voice(slices.Concat(refNotes(t), refNotes(t)), 44100, false)
	clicks(s, 44100, []float64{1.1, 3.3, 5.5, 7.7}, 0.3)
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(0))
	var got [2][]Note
	for i, procs := range []int{1, 8} {
		runtime.GOMAXPROCS(procs)
		notes, err := FromPCM(s, 44100, PCMOptions{Drums: true})
		if err != nil {
			t.Fatal(err)
		}
		got[i] = notes
	}
	if !slices.Equal(got[0], got[1]) {
		t.Errorf("GOMAXPROCS 1 gives\n%v\nGOMAXPROCS 8 gives\n%v\nwant the same notes", got[0], got[1])
	}
}

func TestFromPCMShortMinNoteKeepsANoteInTheFirstFrames(t *testing.T) {
	s := synth([]tone{{Rest, 4}, {69, 1000}}, 44100, true)
	for _, ms := range []int{10, 20} {
		notes, err := FromPCM(s, 44100, PCMOptions{MinNoteMS: ms})
		if err != nil || pitched(notes) == 0 {
			t.Errorf("min note %d ms: %d pitched notes, %v", ms, pitched(notes), err)
		}
	}
}

func TestFromPCMNoteStartsDoNotDriftAtRatesThatAreNotAMultipleOf100Hz(t *testing.T) {
	t.Parallel()
	var ref []tone
	for k := range 20 {
		ref = append(ref, tone{float64(60 + k), 500}, tone{Rest, 500})
	}
	for _, rate := range []int{44100, 22050, 11025, 16000} {
		notes, err := FromPCM(synth(ref, rate, true), rate, PCMOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if errs := onsetErrors(ref, notes); slices.Max(errs) > 15 {
			t.Errorf("%d Hz: onset errors %v ms, want all within 15 ms: a frame is 10 ms, not %d samples", rate, errs, rate*hopMS/1000)
		}
	}
}

func TestFrameRMSHearsOnlyTheSamplesAroundTheFrame(t *testing.T) {
	s := make([]float32, 100)
	s[30] = 1
	var hear []int
	for i, v := range frameRMS(s, 10, 1000, 10) {
		if v > 0 {
			hear = append(hear, i)
		}
	}
	if !slices.Equal(hear, []int{3}) {
		t.Errorf("a click at sample 30, frames every 10 samples, width 10: frames %v hear it, want only frame 3", hear)
	}
}

func TestFromPCMNoiseOrAQuietNoteFarFromTheMelodyMakesNoNote(t *testing.T) {
	t.Parallel()
	const rate = 44100
	hiss := func(ms int, amp float64) []float32 {
		rng := rand.New(rand.NewPCG(3, 4))
		s, last := make([]float32, ms*rate/1000), 0.0
		for i := range s {
			v := rng.Float64() - 0.5
			s[i], last = float32(amp*(v-last)), v
		}
		return s
	}
	consonant := func(ms int, hz, width float64) []float32 {
		rng := rand.New(rand.NewPCG(3, 4))
		r := math.Exp(-math.Pi * width / rate)
		s, y1, y2 := make([]float32, ms*rate/1000), 0.0, 0.0
		for i := range s {
			y := 0.07*(rng.Float64()-0.5) + 2*r*math.Cos(2*math.Pi*hz/rate)*y1 - r*r*y2
			s[i], y1, y2 = float32(y), y, y1
		}
		return s
	}
	scaled := func(s []float32, gain float64) []float32 {
		for i := range s {
			s[i] = float32(float64(s[i]) * gain)
		}
		return s
	}
	sung := func(midi float64) []float32 { return voice([]tone{{midi, 400}}, rate, false) }
	for _, c := range []struct {
		name    string
		samples []float32
		want    []int
	}{
		{"an s between two sung notes", slices.Concat(sung(50), hiss(120, 0.25), sung(52)), []int{50, 52}},
		{"a loud consonant between two sung notes", slices.Concat(sung(50), consonant(120, 3500, 100), sung(52)), []int{50, 52}},
		{"a long low last note 3 dB softer stays", slices.Concat(sung(60), sung(57), scaled(voice([]tone{{45, 1500}}, rate, false), 0.6)), []int{60, 57, 45}},
		{"a quiet low note between two sung notes", slices.Concat(sung(62), scaled(voice([]tone{{48, 150}}, rate, false), 0.3), sung(62)), []int{62, 62}},
		{"a loud high note between two sung notes stays", slices.Concat(sung(57), voice([]tone{{83, 150}}, rate, false), sung(57)), []int{57, 83, 57}},
	} {
		t.Run(c.name, func(t *testing.T) {
			notes, err := FromPCM(c.samples, rate, PCMOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var got []int
			for _, n := range notes {
				if n.MIDI != Rest {
					got = append(got, n.MIDI)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("pitched notes %v, want %v", got, c.want)
			}
		})
	}
}

func TestFromPCMVibratoAtASemitoneBorderIsOneNote(t *testing.T) {
	const rate = 44100
	vibrato := func(center, depth, hz float64, ms int) []float32 {
		out := make([]float32, ms*rate/1000)
		phase := 0.0
		for i := range out {
			m := center + depth*math.Sin(2*math.Pi*hz*float64(i)/rate)
			phase += 2 * math.Pi * 440 * math.Pow(2, (m-69)/12) / rate
			v := 0.0
			for h, a := range []float64{1, 0.5, 0.35, 0.25, 0.15} {
				v += 0.12 * a * math.Sin(float64(h+1)*phase)
			}
			out[i] = float32(v)
		}
		return out
	}
	notes, err := FromPCM(vibrato(60.5, 0.6, 5.5, 1200), rate, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var got []int
	for _, n := range notes {
		if n.MIDI != Rest {
			got = append(got, n.MIDI)
		}
	}
	if len(got) != 1 || (got[0] != 60 && got[0] != 61) {
		t.Errorf("pitched notes %v, want one note 60 or 61", got)
	}
}

// partialTone returns ms milliseconds of a tone at the MIDI note midi with
// the given amplitude of each partial.
func partialTone(midi float64, amps []float64, ms, rate int) []float32 {
	out := make([]float32, ms*rate/1000)
	for i := range out {
		phase := 2 * math.Pi * 440 * math.Pow(2, (midi-69)/12) * float64(i) / float64(rate)
		for h, a := range amps {
			out[i] += float32(a * math.Sin(float64(h+1)*phase))
		}
	}
	return out
}

func TestFromPCMQuietSineAnOctaveBelowDoesNotTakeTheMelody(t *testing.T) {
	const rate = 44100
	s := partialTone(69, []float64{0.1}, 800, rate)
	for i, v := range partialTone(57, []float64{0.025}, 800, rate) {
		s[i] += v
	}
	for _, silence := range []int{0, rate} {
		notes, err := FromPCM(append(make([]float32, silence), s...), rate, PCMOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if last := notes[len(notes)-1]; len(notes) > 2 || last.MIDI != 69 {
			t.Errorf("after %d s of silence: FromPCM = %v, want one note 69: the salience of 57 comes from the even partials of 69 and a sine 12 dB below it", silence/rate, notes)
		}
	}
}

func TestFromPCMWeakFirstPartialKeepsItsPitch(t *testing.T) {
	const rate = 44100
	sungAh := []float64{0.02, 0.1, 0.05, 0.04, 0.03, 0.02}
	for _, midi := range []int{57, 69} {
		notes, err := FromPCM(partialTone(float64(midi), sungAh, 800, rate), rate, PCMOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(notes) != 1 || notes[0].MIDI != midi {
			t.Errorf("MIDI %d: FromPCM = %v, want one note %d: 37%% of its salience comes from odd partials", midi, notes, midi)
		}
	}
}

func TestFromPCMLoud100HzToneDoesNotTakeAMelodyAt1kHz(t *testing.T) {
	melody := []tone{{83, 400}, {81, 400}, {84, 400}, {86, 400}, {83, 400}}
	for _, rate := range []int{16000, 44100, 48000} {
		s := synth(melody, rate, false)
		for i := range s {
			s[i] = 0.2*s[i] + float32(0.15*math.Sin(2*math.Pi*100*float64(i)/float64(rate)))
		}
		notes, err := FromPCM(s, rate, PCMOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, f := fMeasure(melody, notes); f < 1 {
			t.Errorf("%d Hz: FromPCM = %v, want %v: the tone is 3.5 dB louder, but equal loudness weights 100 Hz 7 dB below 1 kHz", rate, notes, melody)
		}
	}
}

func TestFromPCMLoneLowSungNoteKeepsItsPitch(t *testing.T) {
	sungAh := []float64{0.1, 0.08, 0.06, 0.04, 0.03, 0.02}
	for _, rate := range []int{16000, 44100, 48000} {
		for _, midi := range []int{40, 45} {
			notes, err := FromPCM(partialTone(float64(midi), sungAh, 800, rate), rate, PCMOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if len(notes) != 1 || notes[0].MIDI != midi {
				t.Errorf("%d Hz, MIDI %d: FromPCM = %v, want one note %d: equal loudness weights its first partial down", rate, midi, notes, midi)
			}
		}
	}
}

func TestFromPCMStartsANewPitchAtItsAttack(t *testing.T) {
	s := synth([]tone{{Rest, 200}, {60, 400}, {67, 400}, {64, 400}, {Rest, 200}}, 44100, true)
	notes, err := FromPCM(s, 44100, PCMOptions{})
	want := map[int]time.Duration{67: 600 * time.Millisecond, 64: 1000 * time.Millisecond}
	got := map[int]time.Duration{}
	for _, n := range notes {
		if _, ok := want[n.MIDI]; ok {
			got[n.MIDI] = n.Start
		}
	}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("starts %v, %v; want %v: snapStarts moves each start back to the attack of the new pitch", got, err, want)
	}
}

// randomMelody returns a melody of n notes from rng for the relation
// tests. It starts with a rest of 110 to 200 ms: more silence before such
// a rest only moves the notes. The notes go from MIDI 57 to 83, so that a
// move of up to 5 semitones stays in 52 to 88, where sine and voice keep
// their pitch. Each note is 1 to 7 semitones from the note before it: a
// repeated pitch splits only at loud levels (splitRise), and an octave
// leap can lock to a partial. A rest of 100 to 200 ms comes before about
// one note in four.
func randomMelody(rng *rand.Rand, n int) []tone {
	m := []tone{{Rest, 110 + 10*rng.IntN(10)}}
	midi := 57 + rng.IntN(27)
	for range n {
		if rng.IntN(4) == 0 {
			m = append(m, tone{Rest, 100 + 10*rng.IntN(11)})
		}
		m = append(m, tone{float64(midi), 150 + 10*rng.IntN(26)})
		next := 57 + rng.IntN(27)
		for next == midi || abs(next-midi) > 7 {
			next = 57 + rng.IntN(27)
		}
		midi = next
	}
	return m
}

// scaled returns a copy of s times g.
func scaled(s []float32, g float64) []float32 {
	out := make([]float32, len(s))
	for i, v := range s {
		out[i] = float32(float64(v) * g)
	}
	return out
}

// notesMoved reports whether got has the pitched notes of want, each
// semitones higher, in the same order, with each start and end within tol.
func notesMoved(want, got []Note, semitones int, tol time.Duration) bool {
	isRest := func(n Note) bool { return n.MIDI == Rest }
	w, g := slices.DeleteFunc(slices.Clone(want), isRest), slices.DeleteFunc(slices.Clone(got), isRest)
	if len(w) != len(g) {
		return false
	}
	for i := range w {
		startMove, endMove := g[i].Start-w[i].Start, g[i].Start+g[i].Duration-w[i].Start-w[i].Duration
		if g[i].MIDI != w[i].MIDI+semitones || startMove.Abs() > tol || endMove.Abs() > tol {
			return false
		}
	}
	return true
}

// FuzzFromPCMRelations checks metamorphic relations of [FromPCM] (Chen,
// Cheung and Yiu, HKUST-CS98-01, 1998; Segura et al., IEEE TSE 42(9),
// 2016). Audio has no exact expected notes, but a changed copy of a
// random melody must give notes in a known relation to the notes of the
// melody:
//   - the inverted signal gives the same notes;
//   - a peak from 0 to -40 dBFS gives the same pitches, each start and
//     end within 2 frames;
//   - k frames of silence before the melody make its first rest k frames
//     longer and move each note k frames later;
//   - the melody k semitones higher, |k| <= 5, gives each note k
//     semitones higher, its start and end within 2 frames.
//
// Each run can put a start 1 frame from the true time, so 2 runs can
// differ by 2 frames.
func FuzzFromPCMRelations(f *testing.F) {
	for seed := range uint64(6) {
		f.Add(seed, uint8(8*seed), uint8(1+17*seed), int8(2*seed)-5)
	}
	f.Fuzz(func(t *testing.T, seed uint64, quieterDB, silentFrames uint8, semitones int8) {
		t.Parallel()
		// Step 1: Make a sine or voice melody and find its notes.
		const rate = 44100
		melody := randomMelody(rand.New(rand.NewPCG(seed, 1)), 4)
		render := func(m []tone) []float32 { return synth(m, rate, false) }
		if seed%2 == 1 {
			render = func(m []tone) []float32 { return voice(m, rate, false) }
		}
		x := render(melody)
		notes := func(s []float32) []Note {
			got, err := FromPCM(s, rate, PCMOptions{})
			if err != nil {
				t.Fatalf("melody %v: %v", melody, err)
			}
			return got
		}
		want := notes(x)
		// Step 2: Invert the signal.
		if got := notes(scaled(x, -1)); !slices.Equal(got, want) {
			t.Errorf("melody %v inverted: %s, want %s", melody, short(got), short(want))
		}
		// Step 3: Set the peak to 0 to -40 dBFS.
		peak := 0.0
		for _, v := range x {
			peak = max(peak, math.Abs(float64(v)))
		}
		peakDB := -float64(quieterDB % 41)
		if got := notes(scaled(x, math.Pow(10, peakDB/20)/peak)); !notesMoved(want, got, 0, 2*hopMS*time.Millisecond) {
			t.Errorf("melody %v at a peak of %.0f dBFS: %s, want %s within 2 frames", melody, peakDB, short(got), short(want))
		}
		// Step 4: Put k frames of silence before the melody.
		k := 1 + int(silentFrames%100)
		shift := time.Duration(k) * hopMS * time.Millisecond
		later := slices.Clone(want)
		for i := range later {
			later[i].Start += shift
		}
		later[0].Start, later[0].Duration = 0, later[0].Duration+shift
		got := notes(append(make([]float32, k*rate*hopMS/1000), x...))
		if want[0].MIDI != Rest || !slices.Equal(got, later) {
			t.Errorf("melody %v after %d silent frames: %s, want %s", melody, k, short(got), short(later))
		}
		// Step 5: Move the melody by up to 5 semitones.
		up := int(semitones % 6)
		moved := slices.Clone(melody)
		for i := range moved {
			if moved[i].midi != Rest {
				moved[i].midi += float64(up)
			}
		}
		if got := notes(render(moved)); !notesMoved(want, got, up, 2*hopMS*time.Millisecond) {
			t.Errorf("melody %v %d semitones up: %s, want %s moved, within 2 frames", melody, up, short(got), short(want))
		}
	})
}

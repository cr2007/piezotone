package piezotone

import (
	"errors"
	"fmt"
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

// harmonics returns a wave with the given amplitude of each partial.
func harmonics(amps ...float64) func(phase float64) float64 {
	return func(phase float64) (v float64) {
		for h, a := range amps {
			v += a * math.Sin(float64(h+1)*phase)
		}
		return v
	}
}

// sung is the wave of a sung vowel.
var sung = harmonics(0.12, 0.06, 0.042, 0.03, 0.018)

// steady is the bend of a note that keeps its pitch.
func steady(float64) float64 { return 0 }

// play returns the samples of tones at rate. Each tone sounds for the
// first percent of its time, then stops. bend gives the semitones to add
// at a time in seconds after the start of the tone.
func play(tones []tone, rate, percent int, wave, bend func(float64) float64) []float32 {
	var out []float32
	phase := 0.0
	for _, n := range tones {
		phaseStep := 2 * math.Pi * 440 * math.Pow(2, (n.midi-69)/12) / float64(rate)
		length := int(int64(n.ms) * int64(rate) / 1000)
		for i := range length {
			v := 0.0
			if n.midi != Rest && i < length*percent/100 {
				phase += phaseStep * math.Pow(2, bend(float64(i)/float64(rate))/12)
				v = wave(phase)
			}
			out = append(out, float32(v))
		}
	}
	return out
}

func synth(tones []tone, rate int, square bool) []float32 {
	sine := harmonics(0.5)
	if square {
		return play(tones, rate, 100, func(phase float64) float64 { return math.Copysign(0.5, sine(phase)) }, steady)
	}
	return play(tones, rate, 100, sine, steady)
}

func voice(tones []tone, rate int) []float32 { return play(tones, rate, 95, sung, steady) }

// withSine adds a sine to s and returns s.
func withSine(s []float32, rate int, hz, amp float64) []float32 {
	for i := range s {
		s[i] += float32(amp * math.Sin(2*math.Pi*hz*float64(i)/float64(rate)))
	}
	return s
}

// withClicks adds a noise burst of 20 ms to s at each time in seconds and
// returns s.
func withClicks(s []float32, rate int, amp float64, at ...float64) []float32 {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, a := range at {
		i0 := int(a * float64(rate))
		for j := range rate / 50 {
			if i0+j < len(s) {
				s[i0+j] += float32(amp * math.Exp(-float64(j)/float64(rate/200)) * (2*rng.Float64() - 1))
			}
		}
	}
	return s
}

func ringtone(melody []tone, rate int) []float32 {
	const dSharp3Hz, aSharp3Hz = 155.56, 233.08
	s := play(melody, rate, 100, harmonics(0.15, 0.1, 0.25), steady)
	return withSine(withSine(s, rate, dSharp3Hz, 0.12), rate, aSharp3Hz, 0.08)
}

// noise returns n samples of white noise from -0.5 to 0.5 after filter.
func noise(seed uint64, n int, filter func(v float64) float64) []float32 {
	rng := rand.New(rand.NewPCG(seed, seed+1))
	s := make([]float32, n)
	for i := range s {
		s[i] = float32(filter(rng.Float64() - 0.5))
	}
	return s
}

func white(v float64) float64 { return v }

// scaled returns a copy of s times g.
func scaled(s []float32, g float64) []float32 {
	out := make([]float32, len(s))
	for i, v := range s {
		out[i] = float32(float64(v) * g)
	}
	return out
}

// fMeasure returns the note F-measure of mir_eval: a note matches when its
// start is within 50 ms and its pitch within half a semitone. The first
// note of est starts at 0.
func fMeasure(ref []tone, est []Note) float64 {
	// Step 1: Make lists of pitches and starts, with no rests.
	var want, got []tone
	startMS := 0
	for _, n := range ref {
		if n.midi != Rest {
			want = append(want, tone{n.midi, startMS})
		}
		startMS += n.ms
	}
	for _, n := range est {
		if n.MIDI != Rest {
			got = append(got, tone{float64(n.MIDI), int(n.Start.Milliseconds())})
		}
	}
	// Step 2: Find the largest matching with augmenting paths.
	matchOf := map[int]int{}
	var augment func(i int, seen map[int]bool) bool
	augment = func(i int, seen map[int]bool) bool {
		for j, g := range got {
			if seen[j] || abs(want[i].ms-(g.ms-got[0].ms)) > 50 || math.Abs(want[i].midi-g.midi) > 0.5 {
				continue
			}
			seen[j] = true
			if other, taken := matchOf[j]; !taken || augment(other, seen) {
				matchOf[j] = i
				return true
			}
		}
		return false
	}
	for i := range want {
		augment(i, map[int]bool{})
	}
	return 2 * float64(len(matchOf)) / float64(len(want)+len(got))
}

func abs(x int) int { return max(x, -x) }

func checkTranscription(t *testing.T, ref []tone, samples []float32, rate int) {
	t.Helper()
	notes, err := FromPCM(samples, rate, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	checkMelody(t, notes)
	if f := fMeasure(ref, notes); f < 1 {
		t.Errorf("F-measure %.3f, want 1: %v", f, notes)
	}
}

// pcmCase is audio and the melody that [FromPCM] must find in it. A pitch
// in want that is between two semitones accepts both.
type pcmCase struct {
	name     string
	samples  []float32
	rate     int
	o        PCMOptions
	want     []tone
	withinMS int
}

// checkPCM checks that each case gives the notes and rests of want in the
// same order. Each note must start within withinMS of its time in want, and
// the melody must end in the 10 ms frame where want ends.
func checkPCM(t *testing.T, cases []pcmCase) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			notes, err := FromPCM(c.samples, c.rate, c.o)
			checkMelody(t, notes)
			ok, atMS, wantMS := err == nil && len(notes) == len(c.want), 0, 0
			for i := 0; ok && i < len(notes); i++ {
				n, want := notes[i], c.want[i]
				inTime := n.MIDI == Rest || abs(atMS-wantMS) <= c.withinMS
				ok = inTime && math.Abs(float64(n.MIDI)-want.midi) <= 0.5
				atMS += int(n.Duration.Milliseconds())
				wantMS += want.ms
			}
			if !ok || atMS < wantMS || atMS >= wantMS+10 {
				t.Errorf("FromPCM = %s, %v; want %v, each note within %d ms", short(notes), err, c.want, c.withinMS)
			}
		})
	}
}

func TestFromPCMFindsTheNotesOfAMelody(t *testing.T) {
	t.Parallel()
	const rate = 44100
	ref := refNotes(t)
	low := []tone{{40, 400}, {45, 400}, {49, 400}, {57, 400}}
	high := []tone{{83, 400}, {81, 400}, {84, 400}, {86, 400}, {83, 400}}
	tune := []tone{{65, 200}, {67, 200}, {68, 350}, {70, 250}, {68, 200}, {67, 200}, {68, 350},
		{67, 200}, {65, 350}, {63, 400}, {65, 200}, {67, 500}}
	scooped := []tone{{Rest, 200}, {67, 450}, {71, 450}, {69, 450}, {67, 600}, {64, 450}, {62, 450}, {67, 700}}
	scoop := func(sec float64) float64 { return -1.2 * max(0, 1-sec/0.07) }
	repeated := []tone{{Rest, 200}, {72, 545}, {72, 545}, {79, 545}, {79, 545}, {81, 545}, {81, 545}, {79, 1090}}
	hiHats := []float64{0.4725, 1.0175, 1.5625, 2.1075, 2.6525, 3.1975, 3.7425, 4.2875}
	held := []tone{{Rest, 200}, {69, 1200}, {Rest, 800}}
	heldWithHits := withClicks(voice(held, rate), rate, 0.3, 0.5, 0.8, 1.1, 1.6, 1.8)
	struck := []tone{{Rest, 200}, {69, 275}, {Rest, 25}, {69, 275}, {Rest, 25}, {69, 275}, {Rest, 25}, {69, 300},
		{Rest, 200}, {TickMIDI, 15}, {Rest, 185}, {TickMIDI, 15}, {Rest, 385}}
	leaps := []tone{{Rest, 200}, {60, 400}, {67, 400}, {64, 400}, {Rest, 200}}
	leapsFound := []tone{{Rest, 190}, {60, 410}, {67, 400}, {64, 400}, {Rest, 200}}
	minute := []tone{{69, 60000}}
	var scale []tone
	for k := range 20 {
		scale = append(scale, tone{float64(60 + k), 500}, tone{Rest, 500})
	}
	cases := []pcmCase{
		{"quiet audio", scaled(synth(ref, rate, false), 0x1p-30), rate, PCMOptions{}, ref, 50},
		{"a low voice", synth(low, rate, false), rate, PCMOptions{}, low, 50},
		{"a ringtone over a chord", ringtone(tune, rate), rate, PCMOptions{}, tune, 50},
		{"a scooped note starts at its attack", play(scooped, rate, 95, sung, scoop), rate, PCMOptions{}, scooped, 30},
		{"repeated notes with hi-hats off the beat", withClicks(voice(repeated, rate), rate, 0.08, hiHats...), rate, PCMOptions{}, repeated, 30},
		{"without Drums, hits change nothing", heldWithHits, rate, PCMOptions{}, held, 30},
		{"with Drums, hits strike a held note again and tick in a rest", heldWithHits, rate, PCMOptions{Drums: true}, struck, 30},
		{"snapStarts moves each start back to the attack of the new pitch; the first note starts 1 frame early", synth(leaps, rate, true), rate, PCMOptions{}, leapsFound, 0},
		{"sample times do not overflow a 32-bit int after about 48 s", synth(minute, rate, false), rate, PCMOptions{}, minute, 0},
	}
	for _, rate := range []int{44100, 48000} {
		for _, square := range []bool{false, true} {
			samples, gotRate, err := Decode(writeWAV(synth(ref, rate, square), rate, 1, 16, waveFormatPCM, false))
			if err != nil || gotRate != rate {
				t.Fatalf("Decode: %d Hz, %v", gotRate, err)
			}
			cases = append(cases, pcmCase{fmt.Sprintf("WAV at %d Hz, square wave %t", rate, square), samples, rate, PCMOptions{}, ref, 50})
		}
	}
	for _, rate := range []int{16000, 44100, 48000} {
		name := fmt.Sprintf("%d Hz, a 100 Hz tone 3.5 dB louder than the melody: equal loudness weights it 7 dB below 1 kHz", rate)
		s := withSine(scaled(synth(high, rate, false), 0.2), rate, 100, 0.15)
		cases = append(cases, pcmCase{name, s, rate, PCMOptions{}, high, 50})
	}
	for _, rate := range []int{44100, 22050, 11025, 16000} {
		name := fmt.Sprintf("%d Hz, starts do not drift: a frame is 10 ms, not %d samples", rate, rate/100)
		cases = append(cases, pcmCase{name, synth(scale, rate, true), rate, PCMOptions{}, scale, 15})
	}
	checkPCM(t, cases)
}

func TestFromPCMFindsOneNote(t *testing.T) {
	const rate = 44100
	a4 := []tone{{69, 500}}
	sine := synth(a4, rate, false)
	late := []tone{{Rest, 4}, {69, 1000}}
	vibrato := func(sec float64) float64 { return 0.6 * math.Sin(2*math.Pi*5.5*sec) }
	border := []tone{{60.5, 1200}}
	octaves := withSine(withSine(make([]float32, rate*800/1000), rate, 440, 0.1), rate, 220, 0.025)
	cases := []pcmCase{
		{"MaxHz +Inf is no upper limit", sine, rate, PCMOptions{MaxHz: math.Inf(1)}, a4, 0},
		{"the smallest MinHz is no lower limit", sine, rate, PCMOptions{MinHz: math.SmallestNonzeroFloat64}, a4, 0},
		{"SilenceDB -Inf is no silence limit", sine, rate, PCMOptions{SilenceDB: math.Inf(-1)}, a4, 0},
		{"MinHz = MaxHz = 440, Voicing 1: the range has 1 semitone, and a contrast equal to Voicing is voiced", sine, rate, PCMOptions{MinHz: 440, MaxHz: 440, Voicing: 1}, a4, 0},
		{"MinHz at A4", sine, rate, PCMOptions{MinHz: MIDIHz(69)}, a4, 0},
		{"MinNoteMS 10 keeps a note in the first frames", synth(late, rate, true), rate, PCMOptions{MinNoteMS: 10}, []tone{{69, 1004}}, 0},
		{"MinNoteMS 20 keeps a note in the first frames", synth(late, rate, true), rate, PCMOptions{MinNoteMS: 20}, []tone{{69, 1004}}, 0},
		{"vibrato at a semitone border", play(border, rate, 100, sung, vibrato), rate, PCMOptions{}, border, 0},
		{"a sine an octave below and 12 dB lower does not take the note: the salience of 57 comes from the even partials of 69 and that sine", octaves, rate, PCMOptions{}, []tone{{69, 800}}, 0},
		{"the same after 1 s of silence", append(make([]float32, rate), octaves...), rate, PCMOptions{}, []tone{{Rest, 1000}, {69, 800}}, 30},
	}
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		for _, at := range []int{0, 100, 44099} {
			second := []tone{{69, 1000}}
			s := synth(second, rate, false)
			s[at] = float32(bad)
			cases = append(cases, pcmCase{fmt.Sprintf("sample %d is %v and counts as 0", at, bad), s, rate, PCMOptions{}, second, 0})
		}
	}
	for _, midi := range []float64{57, 69} {
		note := []tone{{midi, 800}}
		s := play(note, rate, 100, harmonics(0.02, 0.1, 0.05, 0.04, 0.03, 0.02), steady)
		cases = append(cases, pcmCase{fmt.Sprintf("MIDI %v with a weak first partial: 37%% of its salience comes from odd partials", midi), s, rate, PCMOptions{}, note, 0})
	}
	for _, rate := range []int{16000, 44100, 48000} {
		for _, midi := range []float64{40, 45} {
			note := []tone{{midi, 800}}
			s := play(note, rate, 100, harmonics(0.1, 0.08, 0.06, 0.04, 0.03, 0.02), steady)
			cases = append(cases, pcmCase{fmt.Sprintf("%d Hz, low MIDI %v: equal loudness weights its first partial down", rate, midi), s, rate, PCMOptions{}, note, 0})
		}
	}
	checkPCM(t, cases)
}

func TestFromPCMNoiseOrAQuietNoteFarFromTheMelodyMakesNoNote(t *testing.T) {
	t.Parallel()
	const rate = 44100
	note := func(midi float64, ms int) []float32 { return voice([]tone{{midi, ms}}, rate) }
	last, y1, y2 := 0.0, 0.0, 0.0
	hiss := noise(3, rate*120/1000, func(v float64) float64 {
		rise := v - last
		last = v
		return 0.25 * rise
	})
	r := math.Exp(-math.Pi * 100 / rate)
	consonant := noise(3, rate*120/1000, func(v float64) float64 {
		y1, y2 = 0.07*v+2*r*math.Cos(2*math.Pi*3500/rate)*y1-r*r*y2, y1
		return y1
	})
	steps := synth([]tone{{69, 500}, {72, 500}}, rate, false)
	a4 := synth([]tone{{69, 300}}, rate, false)
	sine6kHz := synth([]tone{{69 + 12*math.Log2(6000.0/440), 200}}, rate, false)
	afterA4 := []tone{{Rest, 200}, {69, 300}}
	checkPCM(t, []pcmCase{
		{"C5 40 dB below A4 is silent (SilenceDB -30)", slices.Concat(steps[:rate/2], scaled(steps[rate/2:], 0.01)), rate, PCMOptions{}, []tone{{69, 500}, {Rest, 500}}, 0},
		{"200 ms of noise do not hide the note after them", slices.Concat(noise(1, rate/5, white), a4), rate, PCMOptions{}, afterA4, 30},
		{"200 ms of a 6 kHz tone above MaxHz do not hide the note after them", slices.Concat(sine6kHz, a4), rate, PCMOptions{MaxHz: 500}, afterA4, 30},
		{"an s between two sung notes", slices.Concat(note(50, 400), hiss, note(52, 400)), rate, PCMOptions{}, []tone{{50, 400}, {Rest, 120}, {52, 400}}, 30},
		{"a loud consonant between two sung notes", slices.Concat(note(50, 400), consonant, note(52, 400)), rate, PCMOptions{}, []tone{{50, 400}, {Rest, 120}, {52, 400}}, 30},
		{"a long low last note 3 dB softer stays", slices.Concat(note(60, 400), note(57, 400), scaled(note(45, 1500), 0.6)), rate, PCMOptions{}, []tone{{60, 400}, {57, 400}, {45, 1425}, {Rest, 75}}, 30},
		{"a quiet low note between two sung notes", slices.Concat(note(62, 400), scaled(note(48, 150), 0.3), note(62, 400)), rate, PCMOptions{}, []tone{{62, 400}, {Rest, 150}, {62, 400}}, 30},
		{"a loud high note between two sung notes stays", slices.Concat(note(57, 400), note(83, 150), note(57, 400)), rate, PCMOptions{}, []tone{{57, 400}, {83, 150}, {57, 400}}, 30},
	})
}

func TestFromPCMSilenceGivesNoNotesError(t *testing.T) {
	for _, c := range []struct{ samples, frames int }{{0, 0}, {44100, 100}, {44101, 101}} {
		_, err := FromPCM(make([]float32, c.samples), 44100, PCMOptions{})
		want := NoNotesError{Seconds: float64(c.samples) / 44100, PeakDB: math.Inf(-1), RMSDB: math.Inf(-1), Frames: c.frames, Voicing: 3}
		var nn *NoNotesError
		if !errors.As(err, &nn) || *nn != want || !strings.Contains(err.Error(), " 0% voiced") {
			t.Errorf("%d samples of silence: %+v, want %+v and 0%% voiced: each 10 ms that starts gets a frame", c.samples, err, want)
		}
	}
}

func TestNoNotesErrorGivesThePercentOfVoicedFrames(t *testing.T) {
	if msg := (&NoNotesError{Frames: 8, Voiced: 2}).Error(); !strings.Contains(msg, " 25% voiced") {
		t.Errorf("2 of 8 frames voiced: %q, want 25%%", msg)
	}
}

func TestFromPCMNoiseGivesNoNotesError(t *testing.T) {
	for _, drums := range []bool{false, true} {
		_, err := FromPCM(noise(1, 2*44100, white), 44100, PCMOptions{Drums: drums})
		var nn *NoNotesError
		if !errors.As(err, &nn) || nn.Seconds != 2 || nn.Frames == 0 || nn.BestContrast >= nn.Voicing || nn.RMSDB > -10 || nn.RMSDB < -12 {
			t.Errorf("noise, Drums %t: %v; want no notes: drum ticks are not pitched notes", drums, err)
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

func TestFromPCMRefusesABadRateOrAnEmptyPitchRange(t *testing.T) {
	silence := make([]float32, 880)
	a4 := synth([]tone{{69, 500}}, 44100, false)
	for _, c := range []struct {
		name    string
		samples []float32
		rate    int
		o       PCMOptions
		want    string
	}{
		{"100 Hz is the lowest rate", silence[:100], 100, PCMOptions{MinHz: 5, MaxHz: 20}, "found no notes"},
		{"1 MHz is the highest rate", silence[:100], 1_000_000, PCMOptions{}, "found no notes"},
		{"50 Hz, where 10 ms is 0 samples", silence[:100], 50, PCMOptions{MinHz: 5, MaxHz: 20}, "sample rate"},
		{"2^31-1 Hz", silence[:100], math.MaxInt32, PCMOptions{}, "sample rate"},
		{"MinHz above MaxHz", silence, 44100, PCMOptions{MinHz: 1000, MaxHz: 500}, "pitch range is empty"},
		{"lowest pitch at the Nyquist frequency", silence, 880, PCMOptions{MinHz: 440}, "pitch range is empty"},
		{"MinHz +Inf leaves no pitch", a4, 44100, PCMOptions{MinHz: math.Inf(1)}, "pitch range is empty"},
		{"the smallest MaxHz leaves no pitch", a4, 44100, PCMOptions{MaxHz: math.SmallestNonzeroFloat64}, "pitch range is empty"},
	} {
		if notes, err := FromPCM(c.samples, c.rate, c.o); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %s, %v; want an error with %q", c.name, short(notes), err, c.want)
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

func TestFromPCMNotesStopAtMIDI127(t *testing.T) {
	notes, err := FromPCM(synth([]tone{{69 + 12*math.Log2(15000.0/440), 500}}, 44100, false), 44100, PCMOptions{MaxHz: 20000})
	var nn *NoNotesError
	if err != nil && !errors.As(err, &nn) {
		t.Fatal(err)
	}
	checkMelody(t, notes)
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
	if f := fMeasure(ref, est); f != 1 {
		t.Errorf("onsets 40 and 100 ms against 0 and 60 ms: F %.2f, want 1 (each pair is within 50 ms)", f)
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

func TestFromPCMQuieterChordKeepsTheMelody(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(11, 12))
	const rate, trials = 44100, 20
	sum := 0.0
	for range trials {
		var melody []tone
		for len(melody) < 8 {
			m := float64(64 + r.IntN(20))
			if len(melody) == 0 || melody[len(melody)-1].midi != m {
				melody = append(melody, tone{m, 250 + 50*r.IntN(6)})
			}
		}
		s, root := synth(melody, rate, true), 40+r.IntN(12)
		for _, k := range []int{root, root + 4, root + 7} {
			withSine(s, rate, MIDIHz(k), 0.12)
		}
		notes, err := FromPCM(s, rate, PCMOptions{})
		if err != nil {
			t.Fatal(err)
		}
		sum += fMeasure(melody, notes)
	}
	if mean := sum / trials; mean < 0.95 {
		t.Errorf("mean F-measure %.3f over %d melodies over a chord 12 dB lower, want 0.95 or more", mean, trials)
	}
}

func TestFromPCMGivesTheSameNotesWithOneOrEightWorkers(t *testing.T) {
	s := withClicks(voice(slices.Concat(refNotes(t), refNotes(t)), 44100), 44100, 0.3, 1.1, 3.3, 5.5, 7.7)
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

func TestFrameRMSHearsOnlyTheSamplesAroundTheFrame(t *testing.T) {
	s := make([]float32, 100)
	s[30] = 1
	want := []float64{3: math.Sqrt(0.1), 9: 0}
	if got := frameRMS(s, 10, 1000, 10); !slices.Equal(got, want) {
		t.Errorf("a click at sample 30, frames every 10 samples, width 10: RMS %v, want %v: only frame 3 hears it", got, want)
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
			render = func(m []tone) []float32 { return voice(m, rate) }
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

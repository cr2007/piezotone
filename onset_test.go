package piezotone

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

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

func TestFixSpikes(t *testing.T) {
	t.Run("3rd partial of D#4 between D#4 and D4 becomes D#4", func(t *testing.T) {
		in := []step{{63, 340}, {82, 640}, {Rest, 60}, {62, 250}}
		if got := fixSpikes(slices.Clone(in)); got[1].midi != 63 {
			t.Errorf("fixSpikes = %v, want the spike on 63", got)
		}
	})
	t.Run("a leap from a low voice up to the melody stays", func(t *testing.T) {
		keep := []step{{51, 300}, {63, 300}, {65, 200}}
		if got := fixSpikes(slices.Clone(keep)); !slices.Equal(got, keep) {
			t.Errorf("fixSpikes = %v, want %v", got, keep)
		}
	})
}

func TestFromPCMDrums(t *testing.T) {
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

func slideMedianByInsertDelete(dst, src []float64, stride, count, half int) {
	win := make([]float64, 0, 2*half+1)
	insert := func(v float64) {
		k, _ := slices.BinarySearch(win, v)
		win = slices.Insert(win, k, v)
	}
	for j := range min(half, count) {
		insert(src[j*stride])
	}
	for i := range count {
		if j := i + half; j < count {
			insert(src[j*stride])
		}
		if j := i - half - 1; j >= 0 {
			k, _ := slices.BinarySearch(win, src[j*stride])
			win = slices.Delete(win, k, k+1)
		}
		dst[i*stride] = win[len(win)/2]
	}
}

func TestSlideMedianMatchesInsertDelete(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for _, count := range []int{0, 1, 2, 7, 8, 9, 16, 17, 18, 300} {
		for _, cols := range []int{1, 3} {
			for _, levels := range []int{2, 5, 1000} {
				src := make([]float64, count*cols)
				for i := range src {
					src[i] = float64(rng.IntN(levels)) / 7
				}
				got, want := make([]float64, len(src)), make([]float64, len(src))
				slideMedian(src, cols, count, 8, func(i int, row []float64) { copy(got[i*cols:], row) })
				for c := range min(cols, len(src)) {
					slideMedianByInsertDelete(want[c:], src[c:], cols, count, 8)
				}
				if !slices.Equal(got, want) {
					t.Fatalf("count %d, cols %d, levels %d: got %v, want %v", count, cols, levels, got, want)
				}
			}
		}
	}
}

func TestFromPCMShortMinNoteWithANoteInTheFirstFrames(t *testing.T) {
	s := synth([]tone{{Rest, 4}, {69, 1000}}, 44100, true)
	for _, ms := range []int{10, 20} {
		notes, err := FromPCM(s, 44100, PCMOptions{MinNoteMS: ms})
		if err != nil || pitched(notes) == 0 {
			t.Errorf("min note %d ms: %d pitched notes, %v", ms, pitched(notes), err)
		}
	}
}

func TestFromPCMNoteStartsDoNotDriftAtRatesThatAreNotAMultipleOf100Hz(t *testing.T) {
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

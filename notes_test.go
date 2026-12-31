package piezotone

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func labelRuns(runs ...[2]int) []int {
	var labels []int
	for _, r := range runs {
		for range r[1] {
			labels = append(labels, r[0])
		}
	}
	return labels
}

func oneIf(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func TestSegmentJoinsSegmentsShorterThanMinNote(t *testing.T) {
	for _, c := range []struct {
		name   string
		labels []int
		want   []step
	}{
		{"a segment of exactly MinNoteMS stays", labelRuns([2]int{60, 10}, [2]int{62, 6}, [2]int{64, 10}), []step{{60, 100}, {62, 60}, {64, 100}}},
		{"a short note at the start joins the next note", labelRuns([2]int{69, 2}, [2]int{72, 20}), []step{{72, 220}}},
		{"a short rest at the start stays", labelRuns([2]int{Rest, 2}, [2]int{72, 20}), []step{{Rest, 20}, {72, 200}}},
		{"a melody of one short note keeps the note", labelRuns([2]int{69, 2}), []step{{69, 20}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := segment(c.labels, 6); !slices.Equal(got, c.want) {
				t.Errorf("segment = %v, want %v", got, c.want)
			}
		})
	}
}

// trueAt returns the indices of the true values in b.
func trueAt(b []bool) []int {
	var at []int
	for i, v := range b {
		if v {
			at = append(at, i)
		}
	}
	return at
}

// trueOnlyAt returns n values that are true only at the given indices.
func trueOnlyAt(n int, at ...int) []bool {
	b := make([]bool, n)
	for _, i := range at {
		b[i] = true
	}
	return b
}

func TestOnsetPeaksAreFluxTopsAboveTheMean(t *testing.T) {
	oneBin := func(gain float32, flux map[int]float32) grid[float32] {
		L := newGrid[float32](40, 1)
		for i := 1; i < L.rows; i++ {
			L.v[i] = L.v[i-1] + gain*flux[i]
		}
		return L
	}
	movingPartial := newGrid[float32](40, 8)
	for i := range movingPartial.rows {
		bin := 3
		if i >= 20 {
			bin = 4
		}
		movingPartial.row(i)[bin] = 1
		if i >= 30 {
			movingPartial.row(i)[6] = 1
		}
	}
	for _, c := range []struct {
		name            string
		L               grid[float32]
		onsets, attacks []int
	}{
		{"an attack over 3 frames is one onset at its top", oneBin(1, map[int]float32{10: 0.5, 11: 1, 12: 0.5}), []int{11}, []int{11}},
		{"a weaker attack 30 ms before a stronger one is no onset", oneBin(1, map[int]float32{10: 0.6, 13: 1}), []int{13}, []int{13}},
		{"a weaker attack 30 ms after a stronger one is no onset", oneBin(1, map[int]float32{10: 1, 13: 0.6}), []int{10}, []int{10}},
		{"a weaker attack 70 ms before a stronger one is an onset", oneBin(1, map[int]float32{10: 0.6, 17: 1}), []int{10, 17}, []int{10, 17}},
		{"a partial that moves one bin at frame 20 is no onset", movingPartial, []int{30}, []int{30}},
		{"a weaker attack before a stronger one in the last frame is no onset", oneBin(1, map[int]float32{38: 0.6, 39: 1}), []int{39}, []int{39}},
		{"only a strong onset is an attack", oneBin(1, map[int]float32{10: 0.12, 30: 1}), []int{10, 30}, []int{30}},
		{"4 times the flux gives the same onsets and attacks", oneBin(4, map[int]float32{10: 0.12, 30: 1}), []int{10, 30}, []int{30}},
	} {
		onsets, attacks := onsetPeaks(c.L)
		if gotOnsets, gotAttacks := trueAt(onsets), trueAt(attacks); !slices.Equal(gotOnsets, c.onsets) || !slices.Equal(gotAttacks, c.attacks) {
			t.Errorf("%s: onsets %v, attacks %v; want onsets %v, attacks %v", c.name, gotOnsets, gotAttacks, c.onsets, c.attacks)
		}
	}
}

func TestFluxGivesTheBitsOfTheLoopWithAnIndexPerNeighbor(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for trial := range 2000 {
		cur, prev, want := make([]float32, 1+trial%40), make([]float32, 1+trial%40), 0.0
		for j := range cur {
			cur[j], prev[j] = 4*rng.Float32()*rng.Float32(), 4*rng.Float32()*rng.Float32()
		}
		for j := range cur {
			ref := max(prev[max(0, j-1)], prev[j], prev[min(len(prev)-1, j+1)])
			want += math.Max(0, float64(cur[j])-float64(ref))
		}
		if got := flux(cur, prev); math.Float64bits(got) != math.Float64bits(want) {
			t.Fatalf("trial %d: flux(%v, %v) = %v, want %v", trial, cur, prev, got, want)
		}
	}
}

func TestSnapStartsMovesAStartBackToAnAttack(t *testing.T) {
	for _, c := range []struct {
		name            string
		steps           []step
		onsets, attacks []int
		want            []step
	}{
		{"a start moves back to the nearest attack", []step{{60, 200}, {62, 200}}, []int{15, 17}, []int{15, 17}, []step{{60, 170}, {62, 230}}},
		{"a short note moves back to its attack", []step{{60, 200}, {62, 60}}, []int{13}, []int{13}, []step{{60, 130}, {62, 130}}},
		{"the note before keeps MinNoteMS", []step{{60, 100}, {62, 200}}, []int{3}, []int{3}, []step{{60, 100}, {62, 200}}},
		{"the note before may shrink to exactly MinNoteMS", []step{{60, 100}, {62, 200}}, []int{6}, []int{6}, []step{{60, 60}, {62, 240}}},
		{"a rest before may shrink to one frame", []step{{Rest, 90}, {62, 200}}, []int{1}, []int{1}, []step{{Rest, 10}, {62, 280}}},
		{"a rest before does not shrink to 0 ms", []step{{60, 200}, {Rest, 50}, {62, 200}}, []int{20}, []int{20}, []step{{60, 200}, {Rest, 50}, {62, 200}}},
		{"a start on an attack stays there", []step{{60, 200}, {62, 200}}, []int{15, 20}, []int{15, 20}, []step{{60, 200}, {62, 200}}},
		{"a new pitch skips a weak onset inside the note before", []step{{60, 200}, {62, 200}}, []int{15, 17}, []int{15}, []step{{60, 150}, {62, 250}}},
		{"a repeat moves to a weak onset: splitRepeats found its attack", []step{{60, 200}, {60, 200}}, []int{15, 17}, []int{15}, []step{{60, 170}, {60, 230}}},
	} {
		frames := 0
		for _, s := range c.steps {
			frames += s.ms / hopMS
		}
		got := snapStarts(slices.Clone(c.steps), trueOnlyAt(frames, c.onsets...), trueOnlyAt(frames, c.attacks...), 6)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: snapStarts = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSplitRepeatsSplitsANoteAtANewAttack(t *testing.T) {
	atPartials := func(midi int) func(hz float64) bool {
		return func(hz float64) bool {
			h := math.Round(hz / MIDIHz(midi))
			return h >= 1 && h <= 6 && math.Abs(midiOf(hz)-midiOf(h*MIDIHz(midi))) < 0.5
		}
	}
	a4 := atPartials(69)
	fromPartial := func(h, hz float64) float64 { return midiOf(hz) - midiOf(h*MIDIHz(93)) }
	for _, c := range []struct {
		name      string
		rate, ss  int
		minF      int
		steps     []step
		level     func(t int, hz float64) float32
		wantSteps []step
	}{
		{"a repeated note splits at its new attack", 44100, 1024, 6, []step{{69, 300}},
			func(t int, hz float64) float32 { return 3 * oneIf(t == 15 && a4(hz)) },
			[]step{{69, 150}, {69, 150}}},
		{"a hit above the fundamental lifts the bands between the partials too, so it does not split the note", 44100, 1024, 6, []step{{69, 300}},
			func(t int, hz float64) float32 { return 3 * oneIf(t == 15 && hz > 1.75*MIDIHz(69)) },
			[]step{{69, 300}}},
		{"a rest never splits", 44100, 1024, 6, []step{{Rest, 300}},
			func(t int, hz float64) float32 {
				return 5*oneIf(hz > 60 && hz < 100) + 3*oneIf(t == 15 && hz > 30 && hz < 60)
			},
			[]step{{Rest, 300}}},
		{"a note of exactly 2 MinNoteMS splits in the middle", 44100, 1024, 6, []step{{69, 120}},
			func(t int, hz float64) float32 { return 3 * oneIf(t == 6 && a4(hz)) },
			[]step{{69, 60}, {69, 60}}},
		{"each part keeps MinNoteMS", 44100, 1024, 6, []step{{69, 300}},
			func(t int, hz float64) float32 { return 3 * oneIf((t == 8 || t == 11) && a4(hz)) },
			[]step{{69, 80}, {69, 220}}},
		{"a split is at the top of the rise, not on its falling side", 44100, 1024, 2, []step{{69, 300}},
			func(t int, hz float64) float32 {
				level := map[int]float32{10: 1, 11: 0.8, 12: 1.6}[t]
				if t >= 13 {
					level = 0.8
				}
				return level * oneIf(a4(hz))
			},
			[]step{{69, 100}, {69, 200}}},
		{"a rise one frame before MinNoteMS splits at MinNoteMS", 44100, 1024, 6, []step{{69, 300}},
			func(t int, hz float64) float32 { return 3 * oneIf(t >= 5 && a4(hz)) },
			[]step{{69, 60}, {69, 240}}},
		{"a partial whose band between partials passes the last bin is not used", 1000, 16, 6, []step{{63, 300}},
			func(t int, hz float64) float32 { return 3 * oneIf(t == 15 && atPartials(63)(hz)) },
			[]step{{63, 300}}},
		{"an attack at the low edge of partial 6 splits the note", 44100, 1024, 6, []step{{93, 300}},
			func(t int, hz float64) float32 { return 3 * oneIf(t == 15 && math.Abs(fromPartial(6, hz)+0.35) < 0.15) },
			[]step{{93, 150}, {93, 150}}},
		{"an attack at partial 7 does not split the note", 44100, 1024, 6, []step{{93, 300}},
			func(t int, hz float64) float32 { return 3 * oneIf(t == 15 && math.Abs(fromPartial(7, hz)) < 0.5) },
			[]step{{93, 300}}},
		{"a split needs the frame after it", 44100, 1024, 1, []step{{69, 100}},
			func(t int, hz float64) float32 { return 3 * oneIf(t == 9 && a4(hz)) },
			[]step{{69, 100}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			rows := 0
			for _, s := range c.steps {
				rows += s.ms / hopMS
			}
			L := newGrid[float32](rows, c.ss/2)
			for i := range rows {
				for j := range L.cols {
					L.v[i*L.cols+j] = c.level(i, float64(j*c.rate)/float64(c.ss))
				}
			}
			if got := splitRepeats(slices.Clone(c.steps), L, c.rate, c.minF); !slices.Equal(got, c.wantSteps) {
				t.Errorf("splitRepeats = %v, want %v", got, c.wantSteps)
			}
		})
	}
}

func TestSplitRepeatsSplitsAtTheTopOfTheRise(t *testing.T) {
	const rate, ss, frames = 44100, 1024, 41
	bin := int(math.Round(MIDIHz(69) * ss / rate))
	for _, c := range []struct {
		name                string
		before, at20, after float32
		want                []step
	}{
		{"a step in level rises for two frames and splits at the first", 0, 3, 3, []step{{69, 200}, {69, 200}}},
		{"a rise that grows for two frames splits where it is largest", 0, 2.5, 4, []step{{69, 210}, {69, 190}}},
	} {
		L := newGrid[float32](frames, ss/2)
		for f := range frames {
			L.row(f)[bin] = []float32{c.before, c.at20, c.after}[min(2, max(0, f-19))]
		}
		if got := splitRepeats([]step{{69, 400}}, L, rate, 6); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAbsorbScoopsFollowsTheAttackRuleOfADR0003(t *testing.T) {
	for _, c := range []struct {
		name    string
		in, out []step
	}{
		{"a scoop 2 semitones below a note twice as long joins it", []step{{60, 50}, {62, 100}}, []step{{62, 150}}},
		{"a short note before a long note 12 semitones away stays", []step{{60, 50}, {72, 400}}, []step{{60, 50}, {72, 400}}},
		{"a short note before a note less than twice as long stays", []step{{60, 60}, {61, 100}}, []step{{60, 60}, {61, 100}}},
		{"a scoop of exactly scoopMS joins", []step{{60, scoopMS}, {62, 400}}, []step{{62, 400 + scoopMS}}},
		{"a short note at the end stays", []step{{60, 400}, {62, 50}}, []step{{60, 400}, {62, 50}}},
	} {
		if got := absorbScoops(slices.Clone(c.in)); !slices.Equal(got, c.out) {
			t.Errorf("%s: absorbScoops(%v) = %v, want %v", c.name, c.in, got, c.out)
		}
	}
}

func TestFixSpikesGivesAPartialThePitchOfItsNeighbor(t *testing.T) {
	for _, c := range []struct {
		name    string
		in, out []step
	}{
		{"3rd partial of D#4 between D#4 and D4 becomes D#4", []step{{63, 340}, {82, 640}, {Rest, 60}, {62, 250}}, []step{{63, 340}, {63, 640}, {Rest, 60}, {62, 250}}},
		{"a leap from a low voice up to the melody stays", []step{{51, 300}, {63, 300}, {65, 200}}, []step{{51, 300}, {63, 300}, {65, 200}}},
		{"a spike after a rest is the 3rd partial of the note before it", []step{{Rest, 100}, {63, 300}, {82, 300}, {62, 300}}, []step{{Rest, 100}, {63, 300}, {63, 300}, {62, 300}}},
		{"a note exactly 12 above both neighbors is their 2nd partial", []step{{60, 300}, {72, 300}, {60, 300}}, []step{{60, 300}, {60, 300}, {60, 300}}},
		{"a spike before the first note is the partial of the note after it", []step{{Rest, 200}, {72, 100}, {60, 400}}, []step{{Rest, 200}, {60, 100}, {60, 400}}},
		{"when both neighbors explain a spike, the note before it wins", []step{{72, 300}, {84, 300}, {65, 300}}, []step{{72, 300}, {72, 300}, {65, 300}}},
	} {
		if got := fixSpikes(slices.Clone(c.in)); !slices.Equal(got, c.out) {
			t.Errorf("%s: fixSpikes(%v) = %v, want %v", c.name, c.in, got, c.out)
		}
	}
}

func TestJoinVibratoJoinsShortSemitoneStepsWithoutAnAttack(t *testing.T) {
	for _, c := range []struct {
		name   string
		steps  []step
		onsets []bool
		want   []step
	}{
		{"a semitone step between two equal notes joins them", []step{{60, 200}, {61, 80}, {60, 200}}, trueOnlyAt(100), []step{{60, 480}}},
		{"a step that starts at an onset stays", []step{{60, 200}, {61, 80}, {60, 200}}, trueOnlyAt(100, 20), []step{{60, 200}, {61, 80}, {60, 200}}},
		{"a rest between equal notes stays", []step{{60, 200}, {Rest, 80}, {60, 200}}, trueOnlyAt(100), []step{{60, 200}, {Rest, 80}, {60, 200}}},
		{"a short step a semitone away joins the note before", []step{{60, 300}, {61, 90}, {62, 300}}, trueOnlyAt(100), []step{{60, 390}, {62, 300}}},
		{"a step two semitones away stays", []step{{60, 300}, {62, 90}, {64, 300}}, trueOnlyAt(100), []step{{60, 300}, {62, 90}, {64, 300}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := joinVibrato(slices.Clone(c.steps), c.onsets); !slices.Equal(got, c.want) {
				t.Errorf("joinVibrato(%v) = %v, want %v", c.steps, got, c.want)
			}
		})
	}
}

func TestMedianOfTakesTheMeanOfTheMiddleTwo(t *testing.T) {
	for _, c := range []struct {
		v    []float64
		want float64
	}{
		{[]float64{3, 1, 2}, 2},
		{[]float64{4, 1, 3, 2}, 2.5},
		{[]float64{5}, 5},
	} {
		if got := medianOf(slices.Clone(c.v)); got != c.want {
			t.Errorf("medianOf(%v) = %g, want %g", c.v, got, c.want)
		}
	}
	if got := medianOf(nil); !math.IsNaN(got) {
		t.Errorf("medianOf(nil) = %g, want NaN", got)
	}
}

func TestFlatnessDB(t *testing.T) {
	for _, c := range []struct {
		name string
		row  []float32
		want float64
	}{
		{"a pure tone is the floor of -60 dB", []float32{0, 5, 0, 0}, -60},
		{"white noise is 0 dB, also with a loud DC bin", []float32{9, 1, 1, 1}, 0},
		{"partials of power 1, 4 and 4 give 10 log10 of the geometric over the arithmetic mean", []float32{0, float32(math.Log1p(1)), float32(math.Log1p(2)), float32(math.Log1p(2))}, 10 * math.Log10(math.Cbrt(1*4*4)/((1+4+4)/3.0))},
	} {
		if got := flatnessDB(c.row); math.Abs(got-c.want) > 1e-4 {
			t.Errorf("%s: flatnessDB(%v) = %g, want %g", c.name, c.row, got, c.want)
		}
	}
}

func TestDropNoiseNotes(t *testing.T) {
	const bins = 8
	for _, c := range []struct {
		name  string
		midis []int
		level float64
		noisy bool
		want  int
	}{
		{"a far quiet note is a breath", []int{60, 62, 84, 64, 65}, 0.5, false, Rest},
		{"a far noisy note is a consonant", []int{60, 62, 84, 64, 65}, 1, true, Rest},
		{"a far tonal note at the same level stays", []int{60, 62, 84, 64, 65}, 1, false, 84},
		{"a near quiet noisy note stays", []int{60, 62, 63, 64, 65}, 0.5, true, 63},
		{"a quiet note exactly farSemitones from the notes around it is far", []int{63, 63, 63 + farSemitones, 63, 63}, 0.5, false, Rest},
		{"a quiet note far from only one of the two notes around it stays", []int{50, 93, 52}, 0.5, false, 52},
		{"a far note 4 dB softer than the notes around it stays", []int{60, 57, 45, 57, 60}, 0.63, false, 45},
	} {
		t.Run(c.name, func(t *testing.T) {
			midis := c.midis
			steps := make([]step, len(midis))
			rms := make([]float64, 10*len(midis))
			L := newGrid[float32](len(rms), bins)
			for k, m := range midis {
				steps[k] = step{m, 100}
				for i := 10 * k; i < 10*(k+1); i++ {
					rms[i] = 1
					L.row(i)[1+k] = 5
					if k == 2 {
						rms[i] = c.level
						if c.noisy {
							for j := range bins {
								L.row(i)[j] = 1
							}
						}
					}
				}
			}
			got := dropNoiseNotes(steps, rms, L)
			want := slices.Clone(midis)
			want[2] = c.want
			for k := range got {
				if got[k].midi != want[k] {
					t.Fatalf("notes %v, want MIDI %v", got, want)
				}
			}
		})
	}
}

func TestJoinABA(t *testing.T) {
	for _, c := range []struct {
		name   string
		steps  []step
		onsets []bool
		want   []step
	}{
		{"a step of exactly vibratoMS joins", []step{{60, 200}, {61, vibratoMS}, {60, 200}}, trueOnlyAt(100), []step{{60, 400 + vibratoMS}}},
		{"a step that ends at an onset stays", []step{{60, 200}, {61, 80}, {60, 200}}, trueOnlyAt(100, 28), []step{{60, 200}, {61, 80}, {60, 200}}},
		{"the onset check counts the frames of the steps before", []step{{62, 200}, {60, 200}, {61, 80}, {60, 200}}, trueOnlyAt(100, 40), []step{{62, 200}, {60, 200}, {61, 80}, {60, 200}}},
		{"the onset check counts the frames of a join", []step{{60, 200}, {61, 80}, {60, 200}, {61, 80}, {60, 200}}, trueOnlyAt(100, 48), []step{{60, 480}, {61, 80}, {60, 200}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := joinABA(slices.Clone(c.steps), c.onsets); !slices.Equal(got, c.want) {
				t.Errorf("joinABA(%v) = %v, want %v", c.steps, got, c.want)
			}
		})
	}
}

func TestHoldNotes(t *testing.T) {
	onsets := trueOnlyAt(100, 40)
	for _, c := range []struct {
		name  string
		steps []step
		want  []step
	}{
		{"a step of exactly vibratoMS stays", []step{{60, 300}, {61, vibratoMS}}, []step{{60, 300}, {61, vibratoMS}}},
		{"the onset check counts the frames of the steps before", []step{{62, 200}, {60, 200}, {61, 50}}, []step{{62, 200}, {60, 200}, {61, 50}}},
		{"the note takes the pitch that holds most of its time", []step{{60, 100}, {61, 90}, {61, 90}}, []step{{61, 280}}},
		{"a new note does not count the time of the note before", []step{{60, 100}, {61, 90}, {Rest, 50}, {62, 100}, {61, 60}}, []step{{60, 190}, {Rest, 50}, {62, 160}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := holdNotes(slices.Clone(c.steps), onsets); !slices.Equal(got, c.want) {
				t.Errorf("holdNotes(%v) = %v, want %v", c.steps, got, c.want)
			}
		})
	}
}

func TestWeightedMedianTakesTheLowerKeyAtAnEvenSplit(t *testing.T) {
	for _, c := range []struct {
		w    []int
		want int
	}{
		{[]int{1, 1, 1}, 1},
		{[]int{1, 1}, 0},
		{[]int{100, 180}, 1},
		{[]int{1, 0, 1}, 0},
		{[]int{0, 0}, 0},
	} {
		if got := weightedMedian(c.w); got != c.want {
			t.Errorf("weightedMedian(%v) = %d, want %d", c.w, got, c.want)
		}
	}
}

func TestHoldNotesAllocatesOnlyTheOutput(t *testing.T) {
	steps := make([]step, 256)
	for k := range steps {
		steps[k] = step{60 + 12*(k%2), 200}
	}
	onsets := make([]bool, 256*20)
	allocs := testing.AllocsPerRun(10, func() { holdNotes(slices.Clone(steps), onsets) })
	if allocs > 12 {
		t.Errorf("holdNotes of 256 notes made %v allocations, want at most 12 (the output and its growth)", allocs)
	}
}

// oldDropNoiseNotes is dropNoiseNotes as it was before the per-note lists
// moved to fixed arrays and before each flatness was computed once. It is
// the reference for TestDropNoiseNotesMatchesTheOldCode.
func oldDropNoiseNotes(steps []step, rms []float64, L grid[float32]) []step {
	first, level := make([]int, len(steps)), make([]float64, len(steps))
	flatness := func(i int) float64 {
		var db []float64
		for t := first[i]; t < min(first[i]+steps[i].ms/hopMS, L.rows); t++ {
			db = append(db, flatnessDB(L.row(t)))
		}
		return medianOf(db)
	}
	var pitched []int
	f := 0
	for i, s := range steps {
		end := min(f+s.ms/hopMS, len(rms))
		first[i], level[i] = f, 20*math.Log10(mean(rms[min(f, end):end]))
		if s.midi != Rest {
			pitched = append(pitched, i)
		}
		f += s.ms / hopMS
	}
	var drop []int
	for k, i := range pitched {
		var around []int
		var levels []float64
		far := 0
		for _, j := range pitched[max(0, k-2):min(len(pitched), k+3)] {
			if j != i {
				around, levels = append(around, j), append(levels, level[j])
				if iabs(steps[i].midi-steps[j].midi) >= farSemitones {
					far++
				}
			}
		}
		if len(around) < 2 || 2*far <= len(around) {
			continue
		}
		if level[i]-medianOf(levels) <= quietDB {
			drop = append(drop, i)
			continue
		}
		var flat []float64
		for _, j := range around {
			flat = append(flat, flatness(j))
		}
		if flatness(i)-medianOf(flat) >= noisierDB {
			drop = append(drop, i)
		}
	}
	for _, i := range drop {
		steps[i].midi = Rest
	}
	return steps
}

// randomJumps returns n steps of wide pitch jumps, rests and zero lengths,
// with a level and a short log spectrum of bins bins that are noisy or
// tonal per step. The spectrum can end before the last step.
func randomJumps(rng *rand.Rand, n, bins int) ([]step, []float64, grid[float32]) {
	steps := make([]step, n)
	frames := 0
	for k := range steps {
		steps[k] = step{40 + rng.IntN(60), hopMS * rng.IntN(12)}
		if rng.IntN(6) == 0 {
			steps[k].midi = Rest
		}
		frames += steps[k].ms / hopMS
	}
	rms := make([]float64, frames)
	L := newGrid[float32](max(0, frames-rng.IntN(3)), bins)
	f := 0
	for _, s := range steps {
		level, noisy := rng.Float64(), rng.IntN(3) == 0
		for i := f; i < f+s.ms/hopMS; i++ {
			rms[i] = level * (1 + 0.1*rng.Float64())
			if i >= L.rows {
				continue
			}
			for j := range L.row(i) {
				L.row(i)[j] = 0.01 * rng.Float32()
				if noisy {
					L.row(i)[j] += rng.Float32()
				}
			}
			L.row(i)[1+rng.IntN(bins-1)] = 5
		}
		f += s.ms / hopMS
	}
	return steps, rms, L
}

func TestDropNoiseNotesMatchesTheOldCode(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(3, 4))
	for range 2000 {
		steps, rms, L := randomJumps(rng, 1+rng.IntN(30), 8)
		want := oldDropNoiseNotes(slices.Clone(steps), rms, L)
		if got := dropNoiseNotes(slices.Clone(steps), rms, L); !slices.Equal(got, want) {
			t.Fatalf("dropNoiseNotes(%v) = %v, want %v as the old code", steps, got, want)
		}
	}
}

func TestSplitRepeatsAllocatesNoListPerNote(t *testing.T) {
	steps := make([]step, 64)
	for k := range steps {
		steps[k] = step{60, 400}
	}
	L := newGrid[float32](64*40, 512)
	allocs := testing.AllocsPerRun(10, func() { splitRepeats(steps, L, 44100, 6) })
	if allocs > 10 {
		t.Errorf("splitRepeats of 64 notes made %v allocations, want at most 10 (the output and its growth)", allocs)
	}
}

func TestDropNoiseNotesAllocatesNoListPerNote(t *testing.T) {
	const frames = 100
	steps := make([]step, 256)
	for k := range steps {
		steps[k] = step{40 + 40*(k%2), frames * hopMS}
	}
	rms := make([]float64, frames*len(steps))
	L := newGrid[float32](len(rms), 8)
	for i := range rms {
		rms[i], L.row(i)[1] = 1, 5
	}
	allocs := testing.AllocsPerRun(10, func() { dropNoiseNotes(slices.Clone(steps), rms, L) })
	if allocs > 128 {
		t.Errorf("dropNoiseNotes of %d far notes made %v allocations, want at most 128: half of one per note", len(steps), allocs)
	}
}

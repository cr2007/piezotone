package piezotone

import (
	"math"
	"slices"
	"testing"
)

// stepCase gives the steps that a rule must return for the steps and the
// onsets it gets.
type stepCase struct {
	name   string
	steps  []step
	onsets []bool
	want   []step
}

// unchanged is the want of a case in which the rule keeps the steps.
var unchanged []step

// checkSteps runs rule on each case.
func checkSteps(t *testing.T, rule func(steps []step, onsets []bool) []step, cases []stepCase) {
	t.Helper()
	for _, c := range cases {
		if c.want == nil {
			c.want = c.steps
		}
		if got := rule(slices.Clone(c.steps), c.onsets); !slices.Equal(got, c.want) {
			t.Errorf("%s: the steps %v with onsets at %v gave %v, want %v", c.name, c.steps, trueAt(c.onsets), got, c.want)
		}
	}
}

func TestSegmentJoinsSegmentsShorterThanMinNote(t *testing.T) {
	segmentLabelsOf := func(runs []step, _ []bool) []step {
		var labels []int
		for _, r := range runs {
			labels = append(labels, slices.Repeat([]int{r.midi}, r.ms/hopMS)...)
		}
		return segment(labels, 6)
	}
	checkSteps(t, segmentLabelsOf, []stepCase{
		{"a segment of exactly MinNoteMS stays", []step{{60, 100}, {62, 60}, {64, 100}}, nil, unchanged},
		{"a short note at the start joins the next note", []step{{69, 20}, {72, 200}}, nil, []step{{72, 220}}},
		{"a short rest at the start stays", []step{{Rest, 20}, {72, 200}}, nil, unchanged},
		{"a melody of one short note keeps the note", []step{{69, 20}}, nil, unchanged},
	})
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

func TestSnapStartsMovesAStartBackToAnAttack(t *testing.T) {
	eachOnsetIsAnAttack := func(steps []step, onsets []bool) []step { return snapStarts(steps, onsets, onsets, 6) }
	checkSteps(t, eachOnsetIsAnAttack, []stepCase{
		{"a start moves back to the nearest attack", []step{{60, 200}, {62, 200}}, trueOnlyAt(40, 15, 17), []step{{60, 170}, {62, 230}}},
		{"a short note moves back to its attack", []step{{60, 200}, {62, 60}}, trueOnlyAt(26, 13), []step{{60, 130}, {62, 130}}},
		{"the note before keeps MinNoteMS", []step{{60, 100}, {62, 200}}, trueOnlyAt(30, 3), unchanged},
		{"the note before may shrink to exactly MinNoteMS", []step{{60, 100}, {62, 200}}, trueOnlyAt(30, 6), []step{{60, 60}, {62, 240}}},
		{"a rest before may shrink to one frame", []step{{Rest, 90}, {62, 200}}, trueOnlyAt(29, 1), []step{{Rest, 10}, {62, 280}}},
		{"a rest before does not shrink to 0 ms", []step{{60, 200}, {Rest, 50}, {62, 200}}, trueOnlyAt(45, 20), unchanged},
		{"a start on an attack stays there", []step{{60, 200}, {62, 200}}, trueOnlyAt(40, 15, 20), unchanged},
	})
	onlyFrame15IsAnAttack := func(steps []step, onsets []bool) []step { return snapStarts(steps, onsets, trueOnlyAt(40, 15), 6) }
	checkSteps(t, onlyFrame15IsAnAttack, []stepCase{
		{"a new pitch skips a weak onset inside the note before", []step{{60, 200}, {62, 200}}, trueOnlyAt(40, 15, 17), []step{{60, 150}, {62, 250}}},
		{"a repeat moves to a weak onset: splitRepeats found its attack", []step{{60, 200}, {60, 200}}, trueOnlyAt(40, 15, 17), []step{{60, 170}, {60, 230}}},
	})
}

// levelsFrom returns the level per frame and frequency of a sound that
// starts at frame from, at the frequencies for which at is true. It has one
// of levels per frame and keeps the last one.
func levelsFrom(from int, at func(hz float64) bool, levels ...float32) func(t int, hz float64) float32 {
	return func(t int, hz float64) float32 {
		if t < from || !at(hz) {
			return 0
		}
		return levels[min(t-from, len(levels)-1)]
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
	aboveFundamental := func(hz float64) bool { return hz > 1.75*MIDIHz(69) }
	inBinOfA4 := func(hz float64) bool { return math.Abs(hz-MIDIHz(69)) < 20 }
	fromPartial := func(h, hz float64) float64 { return midiOf(hz) - midiOf(h*MIDIHz(93)) }
	lowEdgeOfPartial6 := func(hz float64) bool { return math.Abs(fromPartial(6, hz)+0.35) < 0.15 }
	partial7 := func(hz float64) bool { return math.Abs(fromPartial(7, hz)) < 0.5 }
	steadyAt86HzWithAHitAt43Hz := func(t int, hz float64) float32 {
		steady := levelsFrom(0, func(hz float64) bool { return hz > 60 && hz < 100 }, 5)
		hit := levelsFrom(15, func(hz float64) bool { return hz > 30 && hz < 60 }, 3, 0)
		return steady(t, hz) + hit(t, hz)
	}
	for _, c := range []struct {
		name           string
		rate, ss, minF int
		in             step
		level          func(t int, hz float64) float32
		want           []step
	}{
		{"a repeated note splits at its new attack", 44100, 1024, 6, step{69, 300}, levelsFrom(15, a4, 3, 0), []step{{69, 150}, {69, 150}}},
		{"a hit above the fundamental lifts the bands between the partials too, so it does not split the note", 44100, 1024, 6, step{69, 300}, levelsFrom(15, aboveFundamental, 3, 0), []step{{69, 300}}},
		{"a rest never splits", 44100, 1024, 6, step{Rest, 300}, steadyAt86HzWithAHitAt43Hz, []step{{Rest, 300}}},
		{"a note of exactly 2 MinNoteMS splits in the middle", 44100, 1024, 6, step{69, 120}, levelsFrom(6, a4, 3, 0), []step{{69, 60}, {69, 60}}},
		{"each part keeps MinNoteMS", 44100, 1024, 6, step{69, 300}, levelsFrom(8, a4, 3, 0, 0, 3, 0), []step{{69, 80}, {69, 220}}},
		{"a split is at the top of the rise, not on its falling side", 44100, 1024, 2, step{69, 300}, levelsFrom(10, a4, 1, 0.8, 1.6, 0.8), []step{{69, 100}, {69, 200}}},
		{"a rise one frame before MinNoteMS splits at MinNoteMS", 44100, 1024, 6, step{69, 300}, levelsFrom(5, a4, 3), []step{{69, 60}, {69, 240}}},
		{"a partial whose band between partials passes the last bin is not used", 1000, 16, 6, step{63, 300}, levelsFrom(15, atPartials(63), 3, 0), []step{{63, 300}}},
		{"an attack at the low edge of partial 6 splits the note", 44100, 1024, 6, step{93, 300}, levelsFrom(15, lowEdgeOfPartial6, 3, 0), []step{{93, 150}, {93, 150}}},
		{"an attack at partial 7 does not split the note", 44100, 1024, 6, step{93, 300}, levelsFrom(15, partial7, 3, 0), []step{{93, 300}}},
		{"a split needs the frame after it", 44100, 1024, 1, step{69, 100}, levelsFrom(9, a4, 3, 0), []step{{69, 100}}},
		{"a step in level rises for two frames and splits at the first", 44100, 1024, 6, step{69, 400}, levelsFrom(20, inBinOfA4, 3), []step{{69, 200}, {69, 200}}},
		{"a rise that grows for two frames splits where it is largest", 44100, 1024, 6, step{69, 400}, levelsFrom(20, inBinOfA4, 2.5, 4), []step{{69, 210}, {69, 190}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			L := newGrid[float32](c.in.ms/hopMS, c.ss/2)
			for i := range L.v {
				L.v[i] = c.level(i/L.cols, float64(i%L.cols*c.rate)/float64(c.ss))
			}
			if got := splitRepeats([]step{c.in}, L, c.rate, c.minF); !slices.Equal(got, c.want) {
				t.Errorf("splitRepeats = %v, want %v", got, c.want)
			}
		})
	}
}

func TestAbsorbScoopsFollowsTheAttackRuleOfADR0003(t *testing.T) {
	checkSteps(t, func(steps []step, _ []bool) []step { return absorbScoops(steps) }, []stepCase{
		{"a scoop 2 semitones below a note twice as long joins it", []step{{60, 50}, {62, 100}}, nil, []step{{62, 150}}},
		{"a short note before a long note 12 semitones away stays", []step{{60, 50}, {72, 400}}, nil, unchanged},
		{"a short note before a note less than twice as long stays", []step{{60, 60}, {61, 100}}, nil, unchanged},
		{"a scoop of exactly scoopMS joins", []step{{60, scoopMS}, {62, 400}}, nil, []step{{62, 400 + scoopMS}}},
		{"a short note at the end stays", []step{{60, 400}, {62, 50}}, nil, unchanged},
	})
}

func TestFixSpikesGivesAPartialThePitchOfItsNeighbor(t *testing.T) {
	checkSteps(t, func(steps []step, _ []bool) []step { return fixSpikes(steps) }, []stepCase{
		{"3rd partial of D#4 between D#4 and D4 becomes D#4", []step{{63, 340}, {82, 640}, {Rest, 60}, {62, 250}}, nil, []step{{63, 340}, {63, 640}, {Rest, 60}, {62, 250}}},
		{"a leap from a low voice up to the melody stays", []step{{51, 300}, {63, 300}, {65, 200}}, nil, unchanged},
		{"a spike after a rest is the 3rd partial of the note before it", []step{{Rest, 100}, {63, 300}, {82, 300}, {62, 300}}, nil, []step{{Rest, 100}, {63, 300}, {63, 300}, {62, 300}}},
		{"a note exactly 12 above both neighbors is their 2nd partial", []step{{60, 300}, {72, 300}, {60, 300}}, nil, []step{{60, 300}, {60, 300}, {60, 300}}},
		{"a spike before the first note is the partial of the note after it", []step{{Rest, 200}, {72, 100}, {60, 400}}, nil, []step{{Rest, 200}, {60, 100}, {60, 400}}},
		{"when both neighbors explain a spike, the note before it wins", []step{{72, 300}, {84, 300}, {65, 300}}, nil, []step{{72, 300}, {72, 300}, {65, 300}}},
	})
}

func TestJoinVibratoJoinsShortSemitoneStepsWithoutAnAttack(t *testing.T) {
	joinVibrato := func(steps []step, onsets []bool) []step { return holdNotes(joinABA(steps, onsets), onsets) }
	checkSteps(t, joinVibrato, []stepCase{
		{"a semitone step between two equal notes joins them", []step{{60, 200}, {61, 80}, {60, 200}}, trueOnlyAt(100), []step{{60, 480}}},
		{"a step that starts at an onset stays", []step{{60, 200}, {61, 80}, {60, 200}}, trueOnlyAt(100, 20), unchanged},
		{"a rest between equal notes stays", []step{{60, 200}, {Rest, 80}, {60, 200}}, trueOnlyAt(100), unchanged},
		{"a short step a semitone away joins the note before", []step{{60, 300}, {61, 90}, {62, 300}}, trueOnlyAt(100), []step{{60, 390}, {62, 300}}},
		{"a step two semitones away stays", []step{{60, 300}, {62, 90}, {64, 300}}, trueOnlyAt(100), unchanged},
	})
}

func TestMedianOfTakesTheMeanOfTheMiddleTwo(t *testing.T) {
	for _, c := range []struct {
		v    []float64
		want float64
	}{
		{[]float64{3, 1, 2}, 2},
		{[]float64{4, 1, 3, 2}, 2.5},
		{[]float64{5}, 5},
		{nil, math.NaN()},
	} {
		if got := medianOf(slices.Clone(c.v)); math.Float64bits(got) != math.Float64bits(c.want) {
			t.Errorf("medianOf(%v) = %g, want %g", c.v, got, c.want)
		}
	}
}

func TestFluxOfAPartialThatMovesByOneBinIsOnlyItsRise(t *testing.T) {
	if got := flux([]float32{1, 4, 2}, []float32{1, 1, 3}); got != 1 {
		t.Errorf("flux %g from 3 in bin 2 to 4 in bin 1, want 1", got)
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

func TestJoinABA(t *testing.T) {
	checkSteps(t, joinABA, []stepCase{
		{"a step of exactly vibratoMS joins", []step{{60, 200}, {61, vibratoMS}, {60, 200}}, trueOnlyAt(100), []step{{60, 400 + vibratoMS}}},
		{"a step between two different notes stays", []step{{60, 200}, {61, vibratoMS}, {62, 200}}, trueOnlyAt(100), unchanged},
		{"a step that ends at an onset stays", []step{{60, 200}, {61, 80}, {60, 200}}, trueOnlyAt(100, 28), unchanged},
		{"the onset check counts the frames of the steps before", []step{{62, 200}, {60, 200}, {61, 80}, {60, 200}}, trueOnlyAt(100, 40), unchanged},
		{"the onset check counts the frames of a join", []step{{60, 200}, {61, 80}, {60, 200}, {61, 80}, {60, 200}}, trueOnlyAt(100, 48), []step{{60, 480}, {61, 80}, {60, 200}}},
	})
}

func TestHoldNotes(t *testing.T) {
	onsets := trueOnlyAt(100, 40)
	checkSteps(t, holdNotes, []stepCase{
		{"a step of exactly vibratoMS stays", []step{{60, 300}, {61, vibratoMS}}, onsets, unchanged},
		{"the onset check counts the frames of the steps before", []step{{62, 200}, {60, 200}, {61, 50}}, onsets, unchanged},
		{"the note takes the pitch that holds most of its time", []step{{60, 100}, {61, 90}, {61, 90}}, onsets, []step{{61, 280}}},
		{"a new note does not count the time of the note before", []step{{60, 100}, {61, 90}, {Rest, 50}, {62, 100}, {61, 60}}, onsets, []step{{60, 190}, {Rest, 50}, {62, 160}}},
		{"a note with half of its time at each pitch takes the lower one", []step{{61, 90}, {60, 90}}, onsets, []step{{60, 180}}},
	})
}

func TestDropNoiseNotes(t *testing.T) {
	const framesPerNote, none = 10, -1
	db := func(v float64) float64 { return math.Pow(10, v/20) }
	for _, c := range []struct {
		name   string
		midis  []int
		levels map[int]float64
		noisy  int
		want   []int
	}{
		{"a far note 5.1 dB softer than the notes around it is a breath", []int{60, 62, 84, 64, 65}, map[int]float64{2: db(-5.1)}, none, []int{60, 62, Rest, 64, 65}},
		{"a far noisy note is a consonant", []int{60, 62, 84, 64, 65}, nil, 2, []int{60, 62, Rest, 64, 65}},
		{"a far tonal note at the same level stays", []int{60, 62, 84, 64, 65}, nil, none, []int{60, 62, 84, 64, 65}},
		{"a near quiet noisy note stays", []int{60, 62, 63, 64, 65}, map[int]float64{2: 0.5}, 2, []int{60, 62, 63, 64, 65}},
		{"a quiet note exactly farSemitones from the notes around it is far", []int{63, 63, 63 + farSemitones, 63, 63}, map[int]float64{2: 0.5}, none, []int{63, 63, Rest, 63, 63}},
		{"a quiet note far from only one of the two notes around it stays", []int{50, 93, 52}, map[int]float64{2: 0.5}, none, []int{50, 93, 52}},
		{"a far note 4.9 dB softer than the notes around it stays", []int{60, 57, 45, 57, 60}, map[int]float64{2: db(-4.9)}, none, []int{60, 57, 45, 57, 60}},
		{"a rest is not a note around a quiet note", []int{Rest, Rest, 62, 64, Rest}, map[int]float64{2: 0.5}, none, []int{Rest, Rest, 62, 64, Rest}},
		{"the level of a note does not count as one around it", []int{60, 84, 62}, map[int]float64{1: 0.3, 2: 0.5}, none, []int{60, Rest, 62}},
		{"a quiet note far from half of the 4 notes around it stays", []int{60, 60, 83, 84, 83, 60, 60}, map[int]float64{3: 0.5}, none, []int{60, 60, 83, 84, 83, 60, 60}},
		{"6 dB below the median of the 4 notes around it is quiet", []int{60, 60, 62, 84, 62, 60, 60}, map[int]float64{0: 0.5, 1: 0.5, 3: db(-9), 5: 0.5, 6: 0.5}, none, []int{60, 60, 62, Rest, 62, 60, 60}},
		{"3 dB below the median of the 4 notes around it is not quiet", []int{60, 60, 62, 84, 62, 60, 60}, map[int]float64{0: 0.5, 1: 0.5, 3: db(-6), 5: 0.5, 6: 0.5}, none, []int{60, 60, 62, 84, 62, 60, 60}},
		{"a noisy note after a quiet one is a consonant too", []int{60, 84, 62, 84, 64, 60}, map[int]float64{1: 0.5}, 3, []int{60, Rest, 62, Rest, 64, 60}},
	} {
		t.Run(c.name, func(t *testing.T) {
			steps, L := make([]step, len(c.midis)), newGrid[float32](framesPerNote*len(c.midis), 8)
			rms := slices.Repeat([]float64{1}, L.rows)
			for i := range rms {
				note := i / framesPerNote
				steps[note] = step{c.midis[note], framesPerNote * hopMS}
				L.row(i)[1+note] = 5
				if level, ok := c.levels[note]; ok {
					rms[i] = level
				}
				if note == c.noisy {
					copy(L.row(i), slices.Repeat([]float32{1}, L.cols))
				}
			}
			var got []int
			for _, s := range dropNoiseNotes(steps, rms, L) {
				got = append(got, s.midi)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("notes %v, want %v", got, c.want)
			}
		})
	}
}

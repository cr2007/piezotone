package piezotone

import (
	"math"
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
			if got := segment(c.labels, 6, hopMS*len(c.labels)); !slices.Equal(got, c.want) {
				t.Errorf("segment = %v, want %v", got, c.want)
			}
		})
	}
}

func TestOnsetPeaksAreTheLargestFluxWithin30ms(t *testing.T) {
	for _, c := range []struct {
		name string
		flux map[int]float32
		want []int
	}{
		{"an attack over 3 frames is one onset at its top", map[int]float32{10: 0.5, 11: 1, 12: 0.5}, []int{11}},
		{"a weaker attack 30 ms before a stronger one is no onset", map[int]float32{10: 0.6, 13: 1}, []int{13}},
		{"a weaker attack 30 ms after a stronger one is no onset", map[int]float32{10: 1, 13: 0.6}, []int{10}},
		{"a weaker attack 70 ms before a stronger one is an onset", map[int]float32{10: 0.6, 17: 1}, []int{10, 17}},
	} {
		t.Run(c.name, func(t *testing.T) {
			L := newGrid[float32](40, 1)
			for i := 1; i < L.rows; i++ {
				L.v[i] = L.v[i-1] + c.flux[i]
			}
			var got []int
			for i, p := range onsetPeaks(L) {
				if p {
					got = append(got, i)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("onsets at frames %v, want %v", got, c.want)
			}
		})
	}
}

func TestSnapStartsMovesAStartBackToTheNearestOnset(t *testing.T) {
	for _, c := range []struct {
		name   string
		steps  []step
		onsets []int
		want   []step
	}{
		{"a start moves back to the nearest onset", []step{{60, 200}, {62, 200}}, []int{15, 17}, []step{{60, 170}, {62, 230}}},
		{"a short note moves back to its onset", []step{{60, 200}, {62, 60}}, []int{13}, []step{{60, 130}, {62, 130}}},
		{"the note before keeps MinNoteMS", []step{{60, 100}, {62, 200}}, []int{3}, []step{{60, 100}, {62, 200}}},
		{"the note before may shrink to exactly MinNoteMS", []step{{60, 100}, {62, 200}}, []int{6}, []step{{60, 60}, {62, 240}}},
		{"a rest before may shrink to one frame", []step{{Rest, 90}, {62, 200}}, []int{1}, []step{{Rest, 10}, {62, 280}}},
		{"a rest before does not shrink to 0 ms", []step{{60, 200}, {Rest, 50}, {62, 200}}, []int{20}, []step{{60, 200}, {Rest, 50}, {62, 200}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			frames := 0
			for _, s := range c.steps {
				frames += s.ms / hopMS
			}
			pk := make([]bool, frames)
			for _, i := range c.onsets {
				pk[i] = true
			}
			if got := snapStarts(slices.Clone(c.steps), pk, 6); !slices.Equal(got, c.want) {
				t.Errorf("snapStarts = %v, want %v", got, c.want)
			}
		})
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

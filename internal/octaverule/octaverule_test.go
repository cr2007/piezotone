package octaverule

import (
	"slices"
	"testing"
)

func TestMove(t *testing.T) {
	midi := Range{Lo: 60, Hi: 107, PerOctave: 12}
	cases := []struct {
		name         string
		in           []Pitch
		want         []int
		shift, folds int
	}{
		{"no notes", nil, nil, 0, 0},
		{"only rests stay", []Pitch{{Value: -1, Weight: 5, Rest: true}}, []int{-1}, 0, 0},
		{"a melody in range stays", []Pitch{{Value: 60, Weight: 1}, {Value: 107, Weight: 1}}, []int{60, 107}, 0, 0},
		{"a low melody moves up by the octaves of its median", []Pitch{{Value: 36, Weight: 3}, {Value: 30, Weight: 1}}, []int{60, 54 + 12}, 2, 1},
		{"a high melody moves down", []Pitch{{Value: 120, Weight: 1}}, []int{108 - 12}, -2, 0},
		{"a short low note folds and the long note stays", []Pitch{{Value: 72, Weight: 40}, {Value: 24, Weight: 3}}, []int{72, 60}, 0, 1},
		{"a note 11 steps above the range moves down one octave", []Pitch{{Value: 118, Weight: 1}}, []int{106}, -1, 0},
		{"the median is the middle of the sorted values", []Pitch{{Value: 48, Weight: 1}, {Value: 36, Weight: 1}, {Value: 60, Weight: 1}}, []int{60, 60, 72}, 1, 1},
		{"an even split takes the lower median", []Pitch{{Value: 36, Weight: 1}, {Value: 48, Weight: 1}}, []int{60, 72}, 2, 0},
		{"a rest keeps its value", []Pitch{{Value: 48, Weight: 1}, {Value: -1, Weight: 9, Rest: true}}, []int{60, -1}, 1, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ps := slices.Clone(c.in)
			shift, folds := Move(ps, midi)
			var got []int
			for _, p := range ps {
				got = append(got, p.Value)
			}
			if !slices.Equal(got, c.want) || shift != c.shift || folds != c.folds {
				t.Errorf("Move = %v, shift %d, folds %d; want %v, %d, %d", got, shift, folds, c.want, c.shift, c.folds)
			}
		})
	}
}

package piezotone

import (
	"fmt"
	"slices"
	"testing"
)

func TestMaskSubharmonicsClearsOnlyTheColumnOfALineBelowMaxSubOddShare(t *testing.T) {
	sal, odd := newGrid[float64](minContourFrames, 8), newGrid[float64](minContourFrames, 8)
	for i := range sal.rows {
		copy(sal.row(i), []float64{0, 0, 0, 10, 0, 1, 10, 1})
		odd.row(i)[3] = 10 * maxSubOddShare
	}
	maskSubharmonics(sal, odd)
	for i := range sal.rows {
		if want := []float64{0, 0, 0, 10, 0, 1, 0, 1}; !slices.Equal(sal.row(i), want) {
			t.Fatalf("frame %d: salience %v, want %v", i, sal.row(i), want)
		}
	}
}

// salLine is a run of equal salience in one column of a salience grid,
// in frames from to to-1.
type salLine struct {
	col, from, to int
	sal           float64
}

func TestTrackContours(t *testing.T) {
	const gap = contourGapFrames
	for _, c := range []struct {
		name   string
		frames int
		lines  []salLine
		want   []string
	}{
		{"a plateau of two equal columns is one peak between them", 12, []salLine{{1, 0, 12, 1}, {2, 0, 12, 1}}, []string{"0:12@1.50"}},
		{"a peak of exactly peakFrameShare of its frame top is strong", 20, []salLine{{1, 0, 10, 2}, {3, 0, 20, 1.4}}, []string{"0:10@1.00", "0:20@3.00"}},
		{"a peak below peakFrameShare of its frame top starts no contour", 50, []salLine{{1, 0, 10, 2}, {3, 0, 10, 1.3}, {5, 10, 50, 1.3}}, []string{"0:10@1.00", "10:40@5.00"}},
		{"a strong peak far below the mean of all strong peaks starts no contour", 30, []salLine{{1, 0, 20, 10}, {5, 20, 30, 1}}, []string{"0:20@1.00"}},
		{"the spread of all strong peaks keeps a frequent lower line", 30, []salLine{{1, 0, 10, 10}, {5, 10, 30, 7}}, []string{"0:10@1.00", "10:20@5.00"}},
		{"a contour grows back from its top to frame 0", 15, []salLine{{2, 0, 15, 10}, {2, 7, 8, 1}}, []string{"0:15@2.00"}},
		{"a contour bridges contourGapFrames frames of weak peaks", 30, []salLine{{2, 0, 30, 5}, {2, 0, 10, 5}, {2, 10 + gap, 30, 5}, {6, 10, 10 + gap, 10}}, []string{"0:30@2.00", "10:10@6.00"}},
		{"a contour follows a glide by the pitch of its last peak", 15, []salLine{{2, 0, 1, 10}, {2, 1, 10, 9}, {3, 5, 10, 8}, {3, 10, 15, 9}}, []string{"0:15@2.00"}},
		{"the first peak of a contour is used", 16, []salLine{{3, 0, 1, 10}, {2, 1, 16, 9}, {3, 1, 16, 8}, {4, 1, 16, 9}, {5, 1, 16, 2}}, []string{"0:16@3.00", "1:15@3.62"}},
		{"of two equally near peaks a contour takes the lower one", 13, []salLine{{3, 0, 1, 10}, {2, 1, 13, 9}, {3, 1, 13, 8}, {4, 1, 13, 9}}, []string{"0:13@3.00", "1:12@3.60"}},
		{"a contour ends after more than contourGapFrames weak frames", 31, []salLine{{2, 0, 31, 5}, {2, 0, 10, 5}, {2, 11 + gap, 31, 5}, {6, 10, 11 + gap, 10}}, []string{"0:10@2.00", "10:11@6.00", "21:10@2.00"}},
		{"the strongest contour comes first", 30, []salLine{{1, 0, 20, 7}, {5, 20, 30, 10}}, []string{"20:10@5.00", "0:20@1.00"}},
		{"a contour that rises to its top starts at its lowest pitch", 16, []salLine{{1, 0, 12, 9}, {2, 6, 16, 9}, {2, 15, 16, 1}}, []string{"0:16@1.00"}},
		{"the salience is 0 outside the grid", 12, []salLine{{0, 0, 12, 1}, {7, 0, 12, 1}}, []string{"0:12@0.00", "0:12@7.00"}},
		{"the columns at both edges move the peaks beside them", 12, []salLine{{0, 0, 12, 1}, {1, 0, 12, 5}, {6, 0, 12, 5}, {7, 0, 12, 1}}, []string{"0:12@0.94", "0:12@6.06"}},
		{"a contour shorter than minContourFrames is dropped", 20, []salLine{{1, 0, minContourFrames - 1, 5}}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, scale := range []float64{1, 0x1p-10} {
				sal := newGrid[float64](c.frames, 8)
				for _, l := range c.lines {
					for i := l.from; i < l.to; i++ {
						sal.row(i)[l.col] += l.sal * scale
					}
				}
				var got []string
				for _, ct := range trackContours(sal) {
					got = append(got, fmt.Sprintf("%d:%d@%.2f", ct.start, len(ct.pitch), ct.pitch[0]))
				}
				if !slices.Equal(got, c.want) {
					t.Errorf("salience times %g: contours (start:frames@pitch) %v, want %v", scale, got, c.want)
				}
			}
		})
	}
}

package piezotone

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func TestOddShareMarksTheOctaveBelowATone(t *testing.T) {
	const rate, lo, nc, frames, tone = 44100, 40, 60, 30, 69
	samples := make([]float32, rate)
	for i := range samples {
		for h := 1.0; h <= partials; h++ {
			samples[i] += float32(math.Sin(2*math.Pi*h*MIDIHz(tone)*float64(i)/rate) / partials)
		}
	}
	size := largestPow2UpTo(rate / 10)
	spec, win, gain := newMagFFT(size).withBuffer(), hann(size), equalLoudness(size, rate)
	frame, mag := make([]float64, size), make([]float64, size/2)
	sal, odd := newGrid[float64](frames, nc), newGrid[float64](frames, nc)
	for i := range frames {
		windowed(frame, samples, frameSample(i+20, rate)-size/2, win)
		harmonicSalience(spec, gain, frame, mag, sal.row(i), odd.row(i), lo, rate)
	}
	line := func(midi int) pitchContour {
		c := pitchContour{pitch: make([]float64, frames)}
		for i := range c.pitch {
			c.pitch[i] = float64(midi - lo)
		}
		return c
	}
	if s := oddShare(sal, odd, line(tone)); s < 0.5 {
		t.Errorf("the tone itself: odd share %.2f, want 0.5 or more", s)
	}
	if s := oddShare(sal, odd, line(tone-12)); s > 0.05 {
		t.Errorf("the octave below the tone gets salience from even partials only: odd share %.2f, want 0.05 or less", s)
	}
}

func TestMaskSubharmonicsFloorsOnlyContoursWithNoOddPartials(t *testing.T) {
	const frames, nc, sub, real = 30, 40, 10, 22
	sal, odd := newGrid[float64](frames, nc), newGrid[float64](frames, nc)
	for i := range frames {
		sal.row(i)[sub], sal.row(i)[real] = 1, 1
		odd.row(i)[real] = 0.6
	}
	mask := maskSubharmonics(sal, odd)
	for i := range frames {
		if !isMasked(mask, i*nc+sub) {
			t.Fatalf("frame %d: the contour with no odd partials is not masked", i)
		}
		if isMasked(mask, i*nc+real) {
			t.Fatalf("frame %d: the contour with odd partials is masked", i)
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
	} {
		t.Run(c.name, func(t *testing.T) {
			sal := newGrid[float64](c.frames, 8)
			for _, l := range c.lines {
				for i := l.from; i < l.to; i++ {
					sal.row(i)[l.col] += l.sal
				}
			}
			var got []string
			for _, ct := range trackContours(sal) {
				got = append(got, fmt.Sprintf("%d:%d@%.2f", ct.start, len(ct.pitch), ct.pitch[0]))
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("contours (start:frames@pitch) %v, want %v", got, c.want)
			}
		})
	}
}

func TestMaskSubharmonicsKeepsAContourWithExactlyMaxSubOddShare(t *testing.T) {
	const frames, nc, col = 10, 8, 3
	sal, odd := newGrid[float64](frames, nc), newGrid[float64](frames, nc)
	for i := range frames {
		sal.row(i)[col], odd.row(i)[col] = 10, 10*maxSubOddShare
	}
	mask := maskSubharmonics(sal, odd)
	for i := range frames {
		if isMasked(mask, i*nc+col) {
			t.Fatalf("frame %d: masked, want it kept: an odd share of exactly %g is no subharmonic", i, maxSubOddShare)
		}
	}
}

// maskSubharmonicsGrid is maskSubharmonics before the mask bitset: it
// sets the cells of logSal to the floor. It is the reference.
func maskSubharmonicsGrid(logSal, sal, odd grid[float64]) {
	floor := math.Log(1e-6)
	for _, c := range trackContours(sal) {
		if oddShare(sal, odd, c) >= maxSubOddShare {
			continue
		}
		for k, p := range c.pitch {
			row := logSal.row(c.start + k)
			for col := max(0, int(math.Floor(p))); col <= min(len(row)-1, int(math.Ceil(p))); col++ {
				row[col] = floor
			}
		}
	}
}

func TestLogSalienceRowGivesTheBitsOfTheMaskedLogSalienceGrid(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	floored := 0
	for trial := range 300 {
		frames, nc := 20+r.IntN(60), 1+r.IntN(72)
		sal, odd, logSal := newGrid[float64](frames, nc), newGrid[float64](frames, nc), newGrid[float64](frames, nc)
		best := make([]float64, frames)
		for i := range frames {
			for c := range nc {
				s := (math.Floor(r.Float64()*4) + r.Float64()) / 4
				sal.row(i)[c], odd.row(i)[c] = s, s*r.Float64()*0.7
				best[i] = max(best[i], s)
			}
			for c, s := range sal.row(i) {
				logSal.row(i)[c] = math.Log(s/best[i] + 1e-6)
			}
		}
		maskSubharmonicsGrid(logSal, sal, odd)
		mask := maskSubharmonics(sal, odd)
		row := make([]float64, nc)
		for i := range frames {
			logSalienceRow(row, sal.row(i), best[i], mask, i*nc)
			for c, want := range logSal.row(i) {
				if math.Float64bits(row[c]) != math.Float64bits(want) {
					t.Fatalf("trial %d, frame %d, column %d: log salience %v, want %v from the masked grid", trial, i, c, row[c], want)
				}
				if isMasked(mask, i*nc+c) {
					floored++
				}
			}
		}
	}
	if floored == 0 {
		t.Fatal("no cell is masked: the test checks only the log")
	}
}

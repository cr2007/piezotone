package piezotone

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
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
	spec := newMagFFT(hann(size), equalLoudness(size, rate))
	sal, odd := newGrid[float64](frames, nc), newGrid[float64](frames, nc)
	for i := range frames {
		mag, top := spec.run(samples, frameSample(i+20, rate)-size/2)
		harmonicSalience(mag, top, sal.row(i), odd.row(i), lo, rate)
	}
	line := func(midi int) pitchContour {
		return pitchContour{pitch: slices.Repeat([]float64{float64(midi - lo)}, frames)}
	}
	if s := oddShare(sal, odd, line(tone)); s < 0.5 {
		t.Errorf("the tone itself: odd share %.2f, want 0.5 or more", s)
	}
	if s := oddShare(sal, odd, line(tone-12)); s > 0.05 {
		t.Errorf("the octave below the tone gets salience from even partials only: odd share %.2f, want 0.05 or less", s)
	}
}

func TestMaskSubharmonicsMasksOnlyContoursWithLittleOddSalience(t *testing.T) {
	type line struct {
		col, len int
		sal, odd float64
		masked   bool
	}
	for _, c := range []struct {
		name       string
		frames, nc int
		lines      []line
	}{
		{"a contour with no odd partials is masked, one with odd partials is kept", 30, 40, []line{{10, 30, 1, 0, true}, {22, 30, 1, 0.6, false}}},
		{"an odd share of exactly maxSubOddShare is no subharmonic", 10, 8, []line{{3, 10, 10, 10 * maxSubOddShare, false}}},
		{"each odd share comes before the first clear: column 4 is in two contours", 30, 8, []line{{3, 30, 1, 0, true}, {4, 30, 1, 0.25, true}, {5, 10, 1.2, 0, true}}},
	} {
		sal, odd := newGrid[float64](c.frames, c.nc), newGrid[float64](c.frames, c.nc)
		for i := range c.frames {
			for _, l := range c.lines {
				if i < l.len {
					sal.row(i)[l.col], odd.row(i)[l.col] = l.sal, l.odd
				}
			}
		}
		maskSubharmonics(sal, odd)
		for i := range c.frames {
			for _, l := range c.lines {
				if isMasked := sal.row(i)[l.col] == 0; isMasked != l.masked {
					t.Fatalf("%s: frame %d, column %d masked: %t, want %t", c.name, i, l.col, !l.masked, l.masked)
				}
			}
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

func TestLogSalienceGivesTheBitsOfTheMaskedLogSalienceGrid(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 4))
	masked := 0
	for trial := range 600 {
		// Step 1: Make the salience and its log.
		frames, nc := 20+r.IntN(60), 1+r.IntN(72)
		sal, odd, want := newGrid[float64](frames, nc), newGrid[float64](frames, nc), newGrid[float64](frames, nc)
		best := make([]float64, frames)
		for i := range frames {
			for c := range nc {
				s := math.Floor(r.Float64()*4) / 4
				if noPlateaus := trial%2 == 0; noPlateaus {
					s += r.Float64() / 4
				}
				sal.row(i)[c], odd.row(i)[c] = s, s*r.Float64()*0.7
			}
			best[i] = slices.Max(sal.row(i))
			for c, s := range sal.row(i) {
				want.row(i)[c] = math.Log(s/best[i] + 1e-6)
			}
		}
		// Step 2: Set the log to its floor on each subharmonic.
		for _, c := range trackContoursAoS(sal) {
			if oddShare(sal, odd, c) >= maxSubOddShare {
				continue
			}
			for k, p := range c.pitch {
				row := want.row(c.start + k)
				row[int(math.Floor(p))], row[int(math.Ceil(p))] = math.Log(1e-6), math.Log(1e-6)
				masked++
			}
		}
		// Step 3: Compare the log of the masked salience.
		maskSubharmonics(sal, odd)
		for i := range frames {
			logSalience(sal.row(i), best[i])
			if best[i] > 0 && !slices.EqualFunc(sal.row(i), want.row(i), sameBits) {
				t.Fatalf("trial %d, frame %d: log salience %v, want %v from the masked grid", trial, i, sal.row(i), want.row(i))
			}
		}
	}
	if masked == 0 {
		t.Fatal("no cell is masked: the test checks only the log")
	}
}

func TestTrackContoursGivesTheContoursOfTheArrayOfPeaks(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(5, 6))
	contours := 0
	for trial := range 500 {
		sal := newGrid[float64](1+r.IntN(80), 1+r.IntN(72))
		for i := range sal.rows {
			for c := range sal.cols {
				sal.row(i)[c] = math.Floor(r.Float64()*float64(1+trial%5)) * (1 + float64(c%3)) / 3
			}
		}
		got, want := trackContours(sal), trackContoursAoS(sal)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("trial %d, %d x %d grid: contours %v, want %v", trial, sal.rows, sal.cols, got, want)
		}
		contours += len(got)
	}
	if contours < 100 {
		t.Fatalf("%d contours in all trials, want 100 or more to test the growth", contours)
	}
}

func TestExtendContourGivesBackTheWeakPeaksAtItsEnd(t *testing.T) {
	sal := grid[float64]{[]float64{1, 1, 1, 1}, 4, 1}
	flags := grid[uint8]{[]uint8{strongPeak | usedPeak, weakPeak, strongPeak, weakPeak}, 4, 1}
	got := extendContour(sal, flags, 0, 0, 1, nil)
	want := []uint8{strongPeak | usedPeak, weakPeak | usedPeak, strongPeak | usedPeak, weakPeak}
	if len(got) != 2 || !slices.Equal(flags.v, want) {
		t.Errorf("the contour got %d peaks and the flags are %v, want 2 and %v: another contour can need the last weak peak", len(got), flags.v, want)
	}
}

// salPeakAoS is a local maximum of the salience of one frame, in
// trackContoursAoS.
type salPeakAoS struct {
	frame        int
	pitch        float64 // semitones from the lowest pitch, with a fraction
	sal          float64
	strong, used bool
}

// trackContoursAoS returns the pitch contours of the salience grid sal, as
// trackContours did when it kept a list of peaks per frame. It is the
// reference.
func trackContoursAoS(sal grid[float64]) []pitchContour {
	// Step 1: Find the peaks of each frame and mark the strong ones.
	peaks := make([][]*salPeakAoS, sal.rows)
	var strong []*salPeakAoS
	sum, sq := 0.0, 0.0
	for i := range peaks {
		row, top := slices.Concat([]float64{0}, sal.row(i), []float64{0}), 0.0
		for c := range sal.cols {
			l, v, r := row[c], row[c+1], row[c+2]
			if v > l && v >= r {
				off, _ := parabolicPeak(l, v, r)
				peaks[i] = append(peaks[i], &salPeakAoS{frame: i, pitch: float64(c) + off, sal: v})
				top = max(top, v)
			}
		}
		for _, p := range peaks[i] {
			if p.sal >= peakFrameShare*top {
				p.strong, sum, strong = true, sum+p.sal, append(strong, p)
			}
		}
	}
	// Step 2: Mark the strong peaks far below the mean as weak.
	mean := sum / float64(len(strong))
	for _, p := range strong {
		sq += (p.sal - mean) * (p.sal - mean)
	}
	for _, p := range strong {
		p.strong = p.sal >= mean-peakSpread*math.Sqrt(sq/float64(len(strong)))
	}
	slices.SortStableFunc(strong, func(a, b *salPeakAoS) int { return cmp.Compare(b.sal, a.sal) })
	// Step 3: Grow a contour from each unused strong peak, highest first.
	var contours []pitchContour
	for _, p := range strong {
		if p.used || !p.strong {
			continue
		}
		p.used = true
		before, after := extendContourAoS(peaks, *p, -1), extendContourAoS(peaks, *p, 1)
		slices.Reverse(before)
		if line := slices.Concat(before, []float64{p.pitch}, after); len(line) >= minContourFrames {
			contours = append(contours, pitchContour{p.frame - len(before), line})
		}
	}
	return contours
}

// extendContourAoS returns the pitches of the peaks that continue a contour
// from the peak last in direction d (1 or -1). It takes the nearest unused
// strong peak within contourStep semitones in each frame, or a weak one for
// up to contourGapFrames frames. The contour ends on a strong peak. It marks
// the peaks it takes as used.
func extendContourAoS(peaks [][]*salPeakAoS, last salPeakAoS, d int) (pitches []float64) {
	// Step 1: Take the nearest strong peak, or a weak one in a gap.
	var weak []*salPeakAoS
	for t := last.frame + d; t >= 0 && t < len(peaks); t += d {
		p := nearestPeakAoS(peaks[t], last.pitch, true)
		if p != nil {
			weak = nil
		} else if p = nearestPeakAoS(peaks[t], last.pitch, false); p != nil && len(weak) < contourGapFrames {
			weak = append(weak, p)
		} else {
			break
		}
		p.used = true
		pitches, last = append(pitches, p.pitch), *p
	}
	// Step 2: Give back the weak peaks at the end.
	for _, p := range weak {
		p.used = false
	}
	return pitches[:len(pitches)-len(weak)]
}

// nearestPeakAoS returns the unused peak of the given strength nearest to
// pitch and less than contourStep semitones from it, or nil.
func nearestPeakAoS(peaks []*salPeakAoS, pitch float64, strong bool) (best *salPeakAoS) {
	maxDist := contourStep
	for _, p := range peaks {
		if d := math.Abs(p.pitch - pitch); !p.used && p.strong == strong && d < maxDist {
			best, maxDist = p, d
		}
	}
	return best
}

package piezotone

import (
	"math"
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
	sal, odd, logSal := newGrid[float64](frames, nc), newGrid[float64](frames, nc), newGrid[float64](frames, nc)
	for i := range frames {
		sal.row(i)[sub], sal.row(i)[real] = 1, 1
		odd.row(i)[real] = 0.6
	}
	maskSubharmonics(logSal, sal, odd)
	for i := range frames {
		if got := logSal.row(i)[sub]; got != math.Log(1e-6) {
			t.Fatalf("frame %d: log salience %g on the contour with no odd partials, want the floor %g", i, got, math.Log(1e-6))
		}
		if got := logSal.row(i)[real]; got != 0 {
			t.Fatalf("frame %d: log salience %g on the contour with odd partials, want it unchanged (0)", i, got)
		}
	}
}

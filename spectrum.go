package piezotone

import (
	"math"
	"math/bits"
	"math/cmplx"
	"slices"

	"github.com/tphakala/simd/f64"
)

// magFFT holds the tables for the magnitude spectrum of windowed real
// frames of one power-of-two size, and the work buffers of one goroutine.
type magFFT struct {
	win, gain   []float64
	order       []int32   // first sample of each pair that the FFT takes as one complex value
	twRe, twIm  []float64 // twiddles of each radix-2 stage, then the factors that split the FFT
	re, im, mag []float64
}

// newMagFFT returns a magFFT for frames of len(win) samples, which is a
// power of 2 and at least 2. The gain has one value for each of the
// len(win)/2 bins.
func newMagFFT(win, gain []float64) magFFT {
	// Step 1: List the sample pairs in bit-reversed order.
	f, h := magFFT{win: win, gain: gain}, len(gain)
	for i := range h {
		f.order = append(f.order, int32(bits.Reverse64(uint64(i))>>bits.LeadingZeros64(uint64(h))))
	}
	// Step 2: Store the twiddles of each stage and the split factors.
	for half := 1; half <= h; half *= 2 {
		for k := range half {
			w := cmplx.Exp(complex(0, -2*math.Pi*float64(k)/float64(2*half)))
			if half == h {
				w *= 0.5i
			}
			f.twRe, f.twIm = append(f.twRe, real(w)), append(f.twIm, imag(w))
		}
	}
	return f.withBuffer()
}

// withBuffer returns a copy of f with its own work buffers, for use in
// one goroutine. The copy shares the tables of f.
func (f magFFT) withBuffer() magFFT {
	h := len(f.gain)
	f.re, f.im, f.mag = make([]float64, h), make([]float64, h), make([]float64, h)
	return f
}

// run returns the magnitudes of bins 0 to n/2-1 of the n samples from
// start on, times the window, and the largest one. Each magnitude is times
// its gain. A sample outside the audio counts as 0. The next call of run
// writes over mag.
func (f magFFT) run(samples []float32, start int) (mag []float64, top float64) {
	// Step 1: Take the frame, with zeros outside the audio.
	h, win := len(f.gain), f.win
	if start < 0 || start+len(win) > len(samples) {
		frame := make([]float32, len(win))
		copy(frame[max(0, -start):], samples[max(0, start):])
		samples, start = frame, 0
	}
	frame := samples[start:][:len(win)]
	// Step 2: Window the samples and pack them in pairs for the FFT.
	re, im, mag := f.re[:h], f.im[:h], f.mag[:h]
	for i, p := range f.order[:h] {
		re[i], im[i] = float64(frame[p])*win[p], float64(frame[p+1])*win[p+1]
	}
	for half := 1; half < h; half *= 2 {
		f64.ButterflyComplexStage(re, im, half, f.twRe[half-1:], f.twIm[half-1:])
	}
	// Step 3: Split the FFT of the pairs into the bins of the frame.
	wr, wi := f.twRe[h-1:][:h], f.twIm[h-1:][:h]
	for k := range mag {
		j := (h - k) & (h - 1)
		dr, di := re[k]-re[j], im[k]+im[j]
		vr := 0.5*(re[k]+re[j]) - (wr[k]*dr - wi[k]*di)
		vi := 0.5*(im[k]-im[j]) - (wr[k]*di + wi[k]*dr)
		mag[k] = vr*vr + vi*vi
	}
	f64.Sqrt(mag, mag)
	f64.Mul(mag, mag, f.gain)
	return mag, f64.Max(mag)
}

// shortLogSpec returns log(1 + 100*|X|/size) of a frame of about 25 ms
// for each of the n frames. Note starts and drum hits use it.
func shortLogSpec(samples []float32, n, rate int) grid[float32] {
	ss := largestPow2UpTo(rate * 25 / 1000)
	L := newGrid[float32](n, ss/2)
	plan := newMagFFT(hann(ss), slices.Repeat([]float64{100 / float64(ss)}, ss/2))
	inBlocks(n, func() func(from, to int) {
		spec := plan.withBuffer()
		return func(from, to int) {
			for i := from; i < to; i++ {
				mag, _ := spec.run(samples, frameSample(i, rate)-ss/2)
				log1pFloat32(L.row(i), mag, spec.re)
			}
		}
	})
	return L
}

// log1pFloat32 puts float32(math.Log1p(x)) into dst for each x of src. No x
// is negative. It rounds a fast log when both ends of its error interval
// give the same float32, and calls math.Log1p when they do not (Ziv, ACM
// TOMS 17(3), 1991). work is a buffer of the same length.
func log1pFloat32(dst []float32, src, work []float64) {
	f64.AddScalar(work, src, 1)
	f64.Log(work, work)
	for i, y := range work {
		maxErr := 1e-14 * (1 + y)
		dst[i] = float32(y - maxErr)
		if dst[i] != float32(y+maxErr) {
			dst[i] = float32(math.Log1p(src[i]))
		}
	}
}

// grid is a matrix of rows by cols values, stored row after row.
type grid[T uint8 | float32 | float64] struct {
	v          []T
	rows, cols int
}

// newGrid returns a grid of rows by cols zeros.
func newGrid[T uint8 | float32 | float64](rows, cols int) grid[T] {
	return grid[T]{make([]T, rows*cols), rows, cols}
}

// row returns row i of g. It shares the memory of g.
func (g grid[T]) row(i int) []T { return g.v[i*g.cols : (i+1)*g.cols] }

// frameSample returns the index of the sample at the time of frame i.
func frameSample(i, rate int) int { return int(int64(i) * int64(rate) * hopMS / 1000) }

// largestPow2UpTo returns the largest power of 2 that is not more than
// limit, or 1 when limit is less than 2.
func largestPow2UpTo(limit int) int {
	p := 1
	for p*2 <= limit {
		p *= 2
	}
	return p
}

// hann returns a periodic Hann window of n samples.
func hann(n int) []float64 {
	w := make([]float64, n)
	for i := range w {
		w[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
	}
	return w
}

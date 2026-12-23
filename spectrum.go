package piezotone

import (
	"math"
	"math/cmplx"
	"slices"
)

// magFFT holds the tables for the magnitude spectrum of real frames of
// one power-of-two size, and a work buffer z.
type magFFT struct {
	z, unpack, stageTw []complex128
	swaps              [][2]int32
}

// newMagFFT returns a magFFT for real frames of n samples. n is a power
// of 2 and at least 2.
func newMagFFT(n int) magFFT {
	// Step 1: Compute the twiddles and the unpack factors.
	h := n / 2
	f := magFFT{z: make([]complex128, h), unpack: make([]complex128, h)}
	tw := make([]complex128, h)
	for k := range tw {
		tw[k] = cmplx.Exp(complex(0, -2*math.Pi*float64(k)/float64(n)))
		f.unpack[k] = 0.5i * tw[k]
	}
	// Step 2: List the bit-reversal swaps of a complex FFT of n/2 points.
	for i, j := 1, 0; i < h; i++ {
		bit := h >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j |= bit
		if i < j {
			f.swaps = append(f.swaps, [2]int32{int32(i), int32(j)})
		}
	}
	// Step 3: Store the twiddles of each FFT stage in order.
	for half := 1; half < h; half <<= 1 {
		step := h / half
		for k := range half {
			f.stageTw = append(f.stageTw, tw[k*step])
		}
	}
	return f
}

// withBuffer returns a copy of f with its own work buffer, for use in
// one goroutine. The copy shares the tables of f.
func (f magFFT) withBuffer() magFFT {
	f.z = make([]complex128, len(f.z))
	return f
}

// run writes the magnitudes of bins 0 to n/2-1 of the real frame x of n
// samples, each times its gain, into mag, and returns the largest one.
func (f magFFT) run(x, gain, mag []float64) (top float64) {
	h := len(f.z)
	for m := range f.z {
		f.z[m] = complex(x[2*m], x[2*m+1])
	}
	fft(f.z, f.swaps, f.stageTw)
	for k := range h {
		a, b := f.z[k], cmplx.Conj(f.z[(h-k)&(h-1)])
		v := 0.5*(a+b) - f.unpack[k]*(a-b)
		mag[k] = math.Sqrt(real(v)*real(v)+imag(v)*imag(v)) * gain[k]
		top = max(top, mag[k])
	}
	return top
}

// fft replaces x with its discrete Fourier transform (radix 2). swaps and
// stageTw come from newMagFFT for a frame of 2*len(x) samples.
func fft(x []complex128, swaps [][2]int32, stageTw []complex128) {
	for _, p := range swaps {
		x[p[0]], x[p[1]] = x[p[1]], x[p[0]]
	}
	n := len(x)
	for half := 1; half < n; half <<= 1 {
		w := stageTw[:half]
		stageTw = stageTw[half:]
		for start := 0; start < n; start += 2 * half {
			lo, hi := x[start:][:len(w)], x[start+half:][:len(w)]
			for k, t := range w {
				a, b := lo[k], hi[k]*t
				lo[k], hi[k] = a+b, a-b
			}
		}
	}
}

// shortLogSpec returns log(1 + 100*|X|/size) of a frame of about 25 ms
// for each of the n frames. Note starts and drum hits use it.
func shortLogSpec(samples []float32, n, rate int) grid[float32] {
	ss := largestPow2UpTo(rate * 25 / 1000)
	win := hann(ss)
	L := newGrid[float32](n, ss/2)
	plan, scale := newMagFFT(ss), slices.Repeat([]float64{100 / float64(ss)}, ss/2)
	inBlocks(n, func() func(from, to int) {
		spec := plan.withBuffer()
		frame, mag := make([]float64, ss), make([]float64, ss/2)
		return func(from, to int) {
			for i := from; i < to; i++ {
				windowed(frame, samples, frameSample(i, rate)-ss/2, win)
				row := L.row(i)
				spec.run(frame, scale, mag)
				for j := range row {
					row[j] = float32(math.Log1p(mag[j]))
				}
			}
		}
	})
	return L
}

// grid is a matrix of rows by cols values, stored row after row.
type grid[T float32 | float64] struct {
	v          []T
	rows, cols int
}

// newGrid returns a grid of rows by cols zeros.
func newGrid[T float32 | float64](rows, cols int) grid[T] {
	return grid[T]{make([]T, rows*cols), rows, cols}
}

// row returns row i of g. It shares the memory of g.
func (g grid[T]) row(i int) []T { return g.v[i*g.cols : (i+1)*g.cols] }

// sub returns rows a to b-1 of g as a grid that shares the memory of g.
func (g grid[T]) sub(a, b int) grid[T] { return grid[T]{g.v[a*g.cols : b*g.cols], b - a, g.cols} }

// windowed fills frame with the samples from start on, times win. A
// sample outside the audio counts as 0.
func windowed(frame []float64, samples []float32, start int, win []float64) {
	if inside := start >= 0 && start+len(frame) <= len(samples); inside {
		for j, v := range samples[start : start+len(frame)] {
			frame[j] = float64(v) * win[j]
		}
		return
	}
	for j := range frame {
		frame[j] = 0
		if k := start + j; k >= 0 && k < len(samples) {
			frame[j] = float64(samples[k]) * win[j]
		}
	}
}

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

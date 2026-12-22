package piezotone

import (
	"math"
	"math/cmplx"
)

type magFFT struct {
	z, unpack, stageTw []complex128
	swaps              [][2]int32
}

func newMagFFT(n int) magFFT {
	h := n / 2
	f := magFFT{z: make([]complex128, h), unpack: make([]complex128, h)}
	tw := make([]complex128, h)
	for k := range tw {
		tw[k] = cmplx.Exp(complex(0, -2*math.Pi*float64(k)/float64(n)))
		f.unpack[k] = 0.5i * tw[k]
	}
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
	for half := 1; half < h; half <<= 1 {
		step := h / half
		for k := range half {
			f.stageTw = append(f.stageTw, tw[k*step])
		}
	}
	return f
}

func (f magFFT) withBuffer() magFFT {
	f.z = make([]complex128, len(f.z))
	return f
}

func (f magFFT) run(x, mag []float64) (top float64) {
	h := len(f.z)
	for m := range f.z {
		f.z[m] = complex(x[2*m], x[2*m+1])
	}
	fft(f.z, f.swaps, f.stageTw)
	for k := range h {
		a, b := f.z[k], cmplx.Conj(f.z[(h-k)&(h-1)])
		v := 0.5*(a+b) - f.unpack[k]*(a-b)
		mag[k] = math.Sqrt(real(v)*real(v) + imag(v)*imag(v))
		top = max(top, mag[k])
	}
	return top
}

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

func shortLogSpec(samples []float32, n, rate int) grid[float32] {
	ss := largestPow2UpTo(rate * 25 / 1000)
	win := hann(ss)
	L := newGrid[float32](n, ss/2)
	plan := newMagFFT(ss)
	inBlocks(n, func() func(from, to int) {
		spec := plan.withBuffer()
		frame, mag := make([]float64, ss), make([]float64, ss/2)
		return func(from, to int) {
			for i := from; i < to; i++ {
				windowed(frame, samples, frameSample(i, rate)-ss/2, win)
				row := L.row(i)
				spec.run(frame, mag)
				for j := range row {
					row[j] = float32(math.Log1p(100 * mag[j] / float64(ss)))
				}
			}
		}
	})
	return L
}

type grid[T float32 | float64] struct {
	v          []T
	rows, cols int
}

func newGrid[T float32 | float64](rows, cols int) grid[T] {
	return grid[T]{make([]T, rows*cols), rows, cols}
}
func (g grid[T]) row(i int) []T { return g.v[i*g.cols : (i+1)*g.cols] }

func (g grid[T]) sub(a, b int) grid[T] { return grid[T]{g.v[a*g.cols : b*g.cols], b - a, g.cols} }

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

func frameSample(i, rate int) int { return i * rate * hopMS / 1000 }

func largestPow2UpTo(limit int) int {
	p := 1
	for p*2 <= limit {
		p *= 2
	}
	return p
}

func hann(n int) []float64 {
	w := make([]float64, n)
	for i := range w {
		w[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
	}
	return w
}

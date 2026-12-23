package piezotone

import (
	"math"
	"math/cmplx"
	"math/rand/v2"
	"slices"
	"testing"
)

func TestMagFFTMatchesDFT(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, n := range []int{2, 8, 1024} {
		x := make([]float64, n)
		for i := range x {
			x[i] = rng.Float64() - 0.5
		}
		mag := make([]float64, n/2)
		newMagFFT(n).run(x, slices.Repeat([]float64{1}, n/2), mag)
		for k := range mag {
			var re, im float64
			for j, v := range x {
				s, c := math.Sincos(-2 * math.Pi * float64(j*k) / float64(n))
				re, im = re+v*c, im+v*s
			}
			if want := math.Hypot(re, im); math.Abs(mag[k]-want) > 1e-9*max(1, want) {
				t.Errorf("n %d, bin %d: %g, want %g", n, k, mag[k], want)
			}
		}
	}
}

func fftByStridedTwiddles(x, twOfDoubleSize []complex128) {
	n := len(x)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j |= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		step := 2 * n / size
		for start := 0; start < n; start += size {
			for k := range size / 2 {
				a, b := x[start+k], x[start+k+size/2]*twOfDoubleSize[k*step]
				x[start+k], x[start+k+size/2] = a+b, a-b
			}
		}
	}
}

func TestFFTMatchesStridedTwiddles(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for _, n := range []int{2, 4, 8, 1024, 4096} {
		f := newMagFFT(n)
		got := make([]complex128, n/2)
		for i := range got {
			got[i] = complex(rng.NormFloat64(), rng.NormFloat64())
		}
		want := slices.Clone(got)
		fft(got, f.swaps, f.stageTw)
		tw := make([]complex128, n/2)
		for k := range tw {
			tw[k] = cmplx.Exp(complex(0, -2*math.Pi*float64(k)/float64(n)))
		}
		fftByStridedTwiddles(want, tw)
		for i := range got {
			if math.Float64bits(real(got[i])) != math.Float64bits(real(want[i])) || math.Float64bits(imag(got[i])) != math.Float64bits(imag(want[i])) {
				t.Fatalf("n %d, bin %d: got %v, want %v", n, i, got[i], want[i])
			}
		}
	}
}

func TestLargestPow2UpToIncludesTheLimit(t *testing.T) {
	for limit, want := range map[int]int{1: 1, 3: 2, 1024: 1024, 1025: 1024, 4410: 4096} {
		if got := largestPow2UpTo(limit); got != want {
			t.Errorf("largestPow2UpTo(%d) = %d, want %d", limit, got, want)
		}
	}
}

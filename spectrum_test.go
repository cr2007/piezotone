package piezotone

import (
	"math"
	"math/cmplx"
	"math/rand/v2"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"testing"
)

func ones(n int) []float64 { return slices.Repeat([]float64{1}, n) }

func sameBits(a, b float64) bool { return math.Float64bits(a) == math.Float64bits(b) }

func radix2Mags(samples []float32, start int, win, gain []float64) (z []complex128, mag []float64) {
	n, h := len(win), len(gain)
	x, tw := make([]float64, n), make([]complex128, h)
	for j := range x {
		if k := start + j; k >= 0 && k < len(samples) {
			x[j] = float64(samples[k]) * win[j]
		}
	}
	z, mag = make([]complex128, h), make([]float64, h)
	for i, j := 0, 0; i < h; i++ {
		z[j] = complex(x[2*i], x[2*i+1])
		tw[i] = cmplx.Exp(complex(0, -2*math.Pi*float64(i)/float64(n)))
		bit := h >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j |= bit
	}
	for half := 1; half < h; half *= 2 {
		for i := range h {
			if i&half != 0 {
				continue
			}
			a, c, w := z[i], z[i+half], tw[i%half*(h/half)]
			b := complex(float64(real(c)*real(w))-float64(imag(c)*imag(w)), float64(real(c)*imag(w))+float64(imag(c)*real(w)))
			z[i], z[i+half] = a+b, a-b
		}
	}
	for k := range mag {
		a, b := z[k], cmplx.Conj(z[(h-k)&(h-1)])
		v := 0.5*(a+b) - 0.5i*tw[k]*(a-b)
		mag[k] = math.Sqrt(real(v)*real(v)+imag(v)*imag(v)) * gain[k]
	}
	return z, mag
}

func TestSpectrumBitsOfTheMagFFTAreThoseOfTheRadix2Loop(t *testing.T) {
	compilerFuses := runtime.GOARCH != "amd64"
	rng := rand.New(rand.NewPCG(7, 8))
	signals := map[string]func() float32{
		"random":     func() float32 { return float32(rng.NormFloat64()) },
		"zeros":      func() float32 { return 0 },
		"sparse":     func() float32 { return float32(rng.IntN(3) / 2) },
		"very small": func() float32 { return math.SmallestNonzeroFloat32 * float32(rng.IntN(9)-4) },
		"very large": func() float32 { return math.MaxFloat32 * (2*rng.Float32() - 1) },
		"all sizes":  func() float32 { return float32(math.Exp(170*rng.Float64()-85) * float64(1-2*rng.IntN(2))) },
	}
	for n := 2; n <= 16384; n *= 2 {
		win, gain, samples := make([]float64, n), make([]float64, n/2), make([]float32, n+n/2)
		for i := range win {
			win[i], gain[i/2] = rng.Float64(), rng.Float64()
		}
		f := newMagFFT(win, gain)
		for name, sample := range signals {
			for i := range samples {
				samples[i] = sample()
			}
			for _, start := range []int{0, -n / 2, n / 4, n - 1} {
				mag, top := f.run(samples, start)
				z, want := radix2Mags(samples, start, win, gain)
				for k, v := range z {
					near := compilerFuses && math.Abs(mag[k]-want[k]) <= 1e-9*top
					if !sameBits(f.re[k], real(v)) || !sameBits(f.im[k], imag(v)) || !near && !sameBits(mag[k], want[k]) {
						t.Fatalf("%s, n %d, start %d, bin %d: FFT %v %v, magnitude %v; want %v, %v", name, n, start, k, f.re[k], f.im[k], mag[k], v, want[k])
					}
				}
				if top != slices.Max(mag) {
					t.Fatalf("%s, n %d, start %d: top %v, want %v", name, n, start, top, slices.Max(mag))
				}
			}
		}
	}
}

func TestSpectrumBitsOfLog1pFloat32AreThoseOfMathLog1p(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 10))
	xs := []float64{0, math.SmallestNonzeroFloat64, math.MaxFloat64, 1, math.Sqrt2 - 1, 1 << 53}
	for e := -1074; e < 1024; e++ {
		for range 200 {
			xs = append(xs, math.Ldexp(1+rng.Float64(), e))
		}
	}
	for range 200_000 {
		y := math.Ldexp(1+rng.Float64(), rng.IntN(40)-30)
		between := (float64(float32(y)) + float64(math.Nextafter32(float32(y), 100))) / 2
		x := math.Expm1(between)
		xs = append(xs, 100*rng.Float64(), x, math.Nextafter(x, 0), math.Nextafter(x, math.Inf(1)))
	}
	got := make([]float32, len(xs))
	log1pFloat32(got, xs, make([]float64, len(xs)))
	for i, x := range xs {
		if want := float32(math.Log1p(x)); math.Float32bits(got[i]) != math.Float32bits(want) {
			t.Fatalf("log1pFloat32(%v) = %v, want %v", x, got[i], want)
		}
	}
}

func TestSpectrumBitsAreTheSameWithoutTheFastInstructions(t *testing.T) {
	if os.Getenv("SIMD_DISABLE") != "" {
		t.Skip("this is the test process of one instruction set")
	}
	for _, off := range []string{"avx512", "avx", "all"} {
		cmd := exec.Command(os.Args[0], "-test.run", "^TestSpectrumBitsOf")
		cmd.Env = append(os.Environ(), "SIMD_DISABLE="+off)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("SIMD_DISABLE=%s: %v\n%s", off, err, out)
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

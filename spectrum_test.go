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

func TestMagFFTMatchesDFT(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, n := range []int{2, 8, 1024} {
		x := make([]float32, n)
		for i := range x {
			x[i] = rng.Float32() - 0.5
		}
		mag, _ := newMagFFT(ones(n), ones(n/2)).run(x, 0)
		for k := range mag {
			var re, im float64
			for j, v := range x {
				s, c := math.Sincos(-2 * math.Pi * float64(j*k) / float64(n))
				re, im = re+float64(v)*c, im+float64(v)*s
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
				a, c, w := x[start+k], x[start+k+size/2], twOfDoubleSize[k*step]
				b := complex(float64(real(c)*real(w))-float64(imag(c)*imag(w)), float64(real(c)*imag(w))+float64(imag(c)*real(w)))
				x[start+k], x[start+k+size/2] = a+b, a-b
			}
		}
	}
}

func radix2Mags(samples []float32, start int, win, gain []float64) (z []complex128, mag []float64, top float64) {
	n, h := len(win), len(gain)
	x := make([]float64, n)
	for j := range x {
		if k := start + j; k >= 0 && k < len(samples) {
			x[j] = float64(samples[k]) * win[j]
		}
	}
	z, mag = make([]complex128, h), make([]float64, h)
	tw := make([]complex128, h)
	for k := range tw {
		z[k] = complex(x[2*k], x[2*k+1])
		tw[k] = cmplx.Exp(complex(0, -2*math.Pi*float64(k)/float64(n)))
	}
	fftByStridedTwiddles(z, tw)
	for k := range mag {
		a, b := z[k], cmplx.Conj(z[(h-k)&(h-1)])
		v := 0.5*(a+b) - 0.5i*tw[k]*(a-b)
		mag[k] = math.Sqrt(real(v)*real(v)+imag(v)*imag(v)) * gain[k]
		top = max(top, mag[k])
	}
	return z, mag, top
}

func firstOtherBits(got, want []float64) int {
	for i := range want {
		if math.Float64bits(got[i]) != math.Float64bits(want[i]) {
			return i
		}
	}
	return -1
}

func TestSpectrumBitsOfTheMagFFTAreThoseOfTheRadix2Loop(t *testing.T) {
	compilerFuses := runtime.GOARCH != "amd64"
	rng := rand.New(rand.NewPCG(7, 8))
	signals := map[string]func(i int) float32{
		"random":     func(int) float32 { return float32(rng.NormFloat64()) },
		"zeros":      func(int) float32 { return 0 },
		"one pulse":  func(i int) float32 { return float32(max(0, 1-i)) },
		"sparse":     func(int) float32 { return float32(rng.IntN(3) / 2) },
		"very small": func(int) float32 { return math.SmallestNonzeroFloat32 * float32(rng.IntN(9)-4) },
		"very large": func(int) float32 { return math.MaxFloat32 * (2*rng.Float32() - 1) },
		"all sizes":  func(int) float32 { return float32(math.Copysign(math.Exp(170*rng.Float64()-85), rng.Float64()-0.5)) },
	}
	for n := 2; n <= 16384; n *= 2 {
		gain := make([]float64, n/2)
		for i := range gain {
			gain[i] = rng.Float64()
		}
		for _, win := range [][]float64{hann(n), ones(n)} {
			f := newMagFFT(win, gain)
			for name, sample := range signals {
				samples := make([]float32, n+n/2)
				for i := range samples {
					samples[i] = sample(i)
				}
				for _, start := range []int{0, -n / 2, n / 4, n - 1} {
					mag, top := f.run(samples, start)
					z, want, wantTop := radix2Mags(samples, start, win, gain)
					for i, v := range z {
						if math.Float64bits(f.re[i]) != math.Float64bits(real(v)) || math.Float64bits(f.im[i]) != math.Float64bits(imag(v)) {
							t.Fatalf("%s, n %d, start %d, FFT value %d: got %v %v, want %v", name, n, start, i, f.re[i], f.im[i], v)
						}
					}
					if i := firstOtherBits(mag, want); !compilerFuses && (i >= 0 || top != wantTop) {
						t.Fatalf("%s, n %d, start %d: first other bin %d, top %v, want %v", name, n, start, i, top, wantTop)
					}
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

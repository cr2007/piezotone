package piezotone

import (
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"slices"
	"testing"
)

func ones(n int) []float64 { return slices.Repeat([]float64{1}, n) }

func sameBits(a, b float64) bool { return math.Float64bits(a) == math.Float64bits(b) }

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

func TestMagFFTCountsASampleOutsideTheAudioAsZero(t *testing.T) {
	const n = 16
	audio := []float32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	padded := slices.Concat(make([]float32, n), audio, make([]float32, n))
	for _, start := range []int{-5, 5} {
		got, _ := newMagFFT(ones(n), ones(n/2)).run(audio, start)
		want, _ := newMagFFT(ones(n), ones(n/2)).run(padded, n+start)
		if !slices.Equal(got, want) {
			t.Errorf("frame from sample %d: %v, want %v", start, got, want)
		}
	}
}

func TestLargestPow2UpTo(t *testing.T) {
	for limit, want := range []int{1, 1, 2, 2, 4} {
		if got := largestPow2UpTo(limit); got != want {
			t.Errorf("largestPow2UpTo(%d) = %d, want %d", limit, got, want)
		}
	}
}

func TestSpectrumBitsAreTheSameWithoutTheFastInstructions(t *testing.T) {
	if os.Getenv("SIMD_DISABLE") != "" {
		t.Skip("this is the test process of one instruction set")
	}
	for _, off := range []string{"avx512", "avx", "all"} {
		t.Run(off, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(os.Args[0], "-test.run", "^(TestSpectrumBitsOf|TestFromPCMFinds)")
			cmd.Env = append(os.Environ(), "SIMD_DISABLE="+off)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("SIMD_DISABLE=%s: %v\n%s", off, err, out)
			}
		})
	}
}

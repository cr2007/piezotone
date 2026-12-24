package piezotone

import (
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"testing"
)

func slideMedianByInsertDelete(dst, src []float64, stride, count, half int) {
	win := make([]float64, 0, 2*half+1)
	insert := func(v float64) {
		k, _ := slices.BinarySearch(win, v)
		win = slices.Insert(win, k, v)
	}
	for j := range min(half, count) {
		insert(src[j*stride])
	}
	for i := range count {
		if j := i + half; j < count {
			insert(src[j*stride])
		}
		if j := i - half - 1; j >= 0 {
			k, _ := slices.BinarySearch(win, src[j*stride])
			win = slices.Delete(win, k, k+1)
		}
		dst[i*stride] = win[len(win)/2]
	}
}

func TestSlideMedianMatchesInsertDelete(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for _, count := range []int{0, 1, 2, 7, 8, 9, 16, 17, 18, 300} {
		for _, cols := range []int{1, 3} {
			for _, levels := range []int{2, 5, 1000} {
				src := make([]float64, count*cols)
				for i := range src {
					src[i] = float64(rng.IntN(levels)) / 7
				}
				got, want := make([]float64, len(src)), make([]float64, len(src))
				slideMedian(src, cols, count, 8, func(i int, row []float64) { copy(got[i*cols:], row) })
				for c := range min(cols, len(src)) {
					slideMedianByInsertDelete(want[c:], src[c:], cols, count, 8)
				}
				if !slices.Equal(got, want) {
					t.Fatalf("count %d, cols %d, levels %d: got %v, want %v", count, cols, levels, got, want)
				}
			}
		}
	}
}

type drumBlip struct {
	frame, bin int
	level      float32
}

func TestDrumOnsetsPicksPeaksAsLibrosa(t *testing.T) {
	silent := func(int) float32 { return 0 }
	flat := func(int) float32 { return 1 }
	quietLowLoudHigh := func(bin int) float32 { return []float32{0.1, 2}[bin/40] }
	for _, c := range []struct {
		name   string
		base   func(bin int) float32
		blips  []drumBlip
		clicks map[int]float32
		want   []int
	}{
		{"a steady sound has no hit", flat, nil, nil, nil},
		{"the mask is soft: a blip that both medians explain equally is a hit", flat, []drumBlip{{20, 40, 3}}, nil, []int{20}},
		{"a hit in the first frames counts", flat, []drumBlip{{2, 40, 3}}, nil, []int{2}},
		{"a frame below a bigger frame of the 30 ms before it is no hit (pre_max)", flat, []drumBlip{{20, 30, 6}, {22, 40, 5}, {25, 50, 4}}, nil, []int{20}},
		{"the mean runs 100 ms after the frame (post_avg): a click 100 ms before a click 10 times as loud is no hit", silent, nil, map[int]float32{20: 0.1, 30: 1}, []int{30}},
		{"a bigger hit 30 ms after a hit is no hit: librosa waits until n - previous_n > wait", flat, []drumBlip{{20, 40, 3}, {23, 60, 6}}, nil, []int{20}},
		{"a bigger hit 40 ms after a hit counts", flat, []drumBlip{{20, 40, 3}, {24, 60, 6}}, nil, []int{20, 24}},
		{"the mask uses the ratio of the two parts, not the level of the band", quietLowLoudHigh, []drumBlip{{20, 10, 6}, {25, 60, 2.6}}, nil, []int{20}},
	} {
		L := newGrid[float32](60, 80)
		for f := range L.rows {
			for k := range L.cols {
				L.row(f)[k] = c.base(k)
			}
		}
		for _, b := range c.blips {
			L.row(b.frame)[b.bin] = b.level
		}
		for f, level := range c.clicks {
			for k := range L.cols {
				L.row(f)[k] = level
			}
		}
		var got []int
		for f, hit := range drumOnsets(L) {
			if hit {
				got = append(got, f)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: hits at frames %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAddDrumsTicksInRestsAndStrikesHeldNotes(t *testing.T) {
	hitsAt := func(n int, frames ...int) []bool {
		pk := make([]bool, n)
		for _, f := range frames {
			pk[f] = true
		}
		return pk
	}
	for _, c := range []struct {
		name string
		in   []step
		pk   []bool
		out  []step
	}{
		{"a hit on the first frame of a rest is a tick at its start", []step{{69, 100}, {Rest, 200}}, hitsAt(30, 10), []step{{69, 100}, {TickMIDI, drumTickMS}, {Rest, 185}}},
		{"a hit less than a tick before the end of a rest is no tick", []step{{Rest, 100}}, hitsAt(10, 9), []step{{Rest, 100}}},
		{"the rest goes on after a tick", []step{{Rest, 200}}, hitsAt(20, 5), []step{{Rest, 50}, {TickMIDI, drumTickMS}, {Rest, 135}}},
		{"a hit within 25 ms of a strike does not strike again", []step{{69, 400}}, hitsAt(40, 20, 21), []step{{69, 175}, {Rest, drumStrikeGapMS}, {69, 200}}},
	} {
		if got := addDrums(c.in, c.pk); !slices.Equal(got, c.out) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.out)
		}
	}
}

func TestExpm1IsMonotoneOnEveryShortLogValue(t *testing.T) {
	if testing.Short() {
		t.Skip("checks about 1.1e9 float32 values")
	}
	largestShortLog := float32(math.Log1p(100 * math.MaxFloat32))
	last := math.Float32bits(math.Nextafter32(largestShortLog, math.MaxFloat32))
	parts := uint64(runtime.GOMAXPROCS(0))
	var wg sync.WaitGroup
	for p := range parts {
		wg.Go(func() {
			from, to := uint64(last)*p/parts, uint64(last)*(p+1)/parts
			prev := math.Expm1(float64(math.Float32frombits(uint32(from))))
			for b := from + 1; b <= to; b++ {
				v := math.Expm1(float64(math.Float32frombits(uint32(b))))
				if v < prev {
					t.Errorf("math.Expm1(%g) = %g is less than math.Expm1 of the float32 below it, %g", math.Float32frombits(uint32(b)), v, prev)
					return
				}
				prev = v
			}
		})
	}
	wg.Wait()
}

func percussiveFluxByThreeExpm1(L grid[float32]) []float64 {
	n, nb := L.rows, L.cols
	src := make([]float64, n*nb)
	for i, v := range L.v {
		src[i] = float64(v)
	}
	harmonic, percussive := make([]float64, n*nb), make([]float64, n*nb)
	for k := range nb {
		slideMedianByInsertDelete(harmonic[k:], src[k:], nb, n, 8)
	}
	for f := range n {
		slideMedianByInsertDelete(percussive[f*nb:], src[f*nb:], 1, nb, 8)
	}
	env, cur, prev := make([]float64, n), make([]float64, nb), make([]float64, nb)
	for f := range n {
		for k := range nb {
			h, p := math.Expm1(harmonic[f*nb+k]), math.Expm1(percussive[f*nb+k])
			m := 0.0
			if p+h > 0 {
				m = p * p / (p*p + 9*h*h)
			}
			cur[k] = math.Log1p(math.Expm1(src[f*nb+k]) * m)
			if f > 0 {
				env[f] += math.Max(0, cur[k]-prev[k])
			}
		}
		cur, prev = prev, cur
	}
	return env
}

func TestPercussiveFluxMatchesThreeExpm1PerCell(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 10))
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(0))
	for _, n := range []int{1, 2, 9, 17, 18, 19, 40, 301} {
		for _, nb := range []int{1, 3, 80} {
			for _, levels := range []int{2, 5, 1 << 20} {
				L := newGrid[float32](n, nb)
				for i := range L.v {
					L.v[i] = float32(rng.IntN(levels)) / float32(levels) * 6
				}
				want := percussiveFluxByThreeExpm1(L)
				for _, procs := range []int{1, 3, 8} {
					runtime.GOMAXPROCS(procs)
					got := percussiveFlux(L)
					for f := range want {
						if math.Float64bits(got[f]) != math.Float64bits(want[f]) {
							t.Fatalf("n %d, bins %d, levels %d, GOMAXPROCS %d, frame %d: flux %v, want %v", n, nb, levels, procs, f, got[f], want[f])
						}
					}
				}
			}
		}
	}
}

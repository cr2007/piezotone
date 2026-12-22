package piezotone

import (
	"math"
	"slices"
	"testing"
)

func TestSplitRepeatsSplitsAtTheTopOfTheRise(t *testing.T) {
	const rate, ss, frames = 44100, 1024, 41
	bin := int(math.Round(MIDIHz(69) * ss / rate))
	for _, c := range []struct {
		name                string
		before, at20, after float32
		want                []step
	}{
		{"a step in level rises for two frames and splits at the first", 0, 3, 3, []step{{69, 200}, {69, 200}}},
		{"a rise that grows for two frames splits where it is largest", 0, 2.5, 4, []step{{69, 210}, {69, 190}}},
	} {
		L := newGrid[float32](frames, ss/2)
		for f := range frames {
			L.row(f)[bin] = []float32{c.before, c.at20, c.after}[min(2, max(0, f-19))]
		}
		if got := splitRepeats([]step{{69, 400}}, L, rate, 6); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAbsorbScoopsFollowsTheAttackRuleOfADR0003(t *testing.T) {
	for _, c := range []struct {
		name    string
		in, out []step
	}{
		{"a scoop 2 semitones below a note twice as long joins it", []step{{60, 50}, {62, 100}}, []step{{62, 150}}},
		{"a short note before a long note 12 semitones away stays", []step{{60, 50}, {72, 400}}, []step{{60, 50}, {72, 400}}},
		{"a short note before a note less than twice as long stays", []step{{60, 60}, {61, 100}}, []step{{60, 60}, {61, 100}}},
		{"a short note at the end stays", []step{{60, 400}, {62, 50}}, []step{{60, 400}, {62, 50}}},
	} {
		if got := absorbScoops(slices.Clone(c.in)); !slices.Equal(got, c.out) {
			t.Errorf("%s: absorbScoops(%v) = %v, want %v", c.name, c.in, got, c.out)
		}
	}
}

func TestFixSpikesNeighbors(t *testing.T) {
	for _, c := range []struct {
		name    string
		in, out []step
	}{
		{"a spike after a rest is the 3rd partial of the note before it", []step{{Rest, 100}, {63, 300}, {82, 300}, {62, 300}}, []step{{Rest, 100}, {63, 300}, {63, 300}, {62, 300}}},
		{"a note exactly 12 above both neighbors is their 2nd partial", []step{{60, 300}, {72, 300}, {60, 300}}, []step{{60, 300}, {60, 300}, {60, 300}}},
		{"a spike before the first note is the partial of the note after it", []step{{Rest, 200}, {72, 100}, {60, 400}}, []step{{Rest, 200}, {60, 100}, {60, 400}}},
		{"when both neighbors explain a spike, the note before it wins", []step{{72, 300}, {84, 300}, {65, 300}}, []step{{72, 300}, {72, 300}, {65, 300}}},
	} {
		if got := fixSpikes(slices.Clone(c.in)); !slices.Equal(got, c.out) {
			t.Errorf("%s: fixSpikes(%v) = %v, want %v", c.name, c.in, got, c.out)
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

func TestAddDrumsTicksAndStrikes(t *testing.T) {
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

func TestLargestPow2UpToIncludesTheLimit(t *testing.T) {
	for limit, want := range map[int]int{1: 1, 3: 2, 1024: 1024, 1025: 1024, 4410: 4096} {
		if got := largestPow2UpTo(limit); got != want {
			t.Errorf("largestPow2UpTo(%d) = %d, want %d", limit, got, want)
		}
	}
}

func TestFrameRMSHearsOnlyTheSamplesAroundTheFrame(t *testing.T) {
	s := make([]float32, 100)
	s[30] = 1
	var hear []int
	for i, v := range frameRMS(s, 10, 1000, 10) {
		if v > 0 {
			hear = append(hear, i)
		}
	}
	if !slices.Equal(hear, []int{3}) {
		t.Errorf("a click at sample 30, frames every 10 samples, width 10: frames %v hear it, want only frame 3", hear)
	}
}

func TestParabolicPeakFindsTheVertex(t *testing.T) {
	for _, c := range []struct {
		name           string
		a, b, c        float64
		offset, logAmp float64
	}{
		{"the vertex of -(x-0.3)^2 is at 0.3 with height 0", -1.69, -0.09, -0.49, 0.3, 0},
		{"a flat top has its peak in the middle", 1, 1, 1, 0, 1},
	} {
		offset, logAmp := parabolicPeak(c.a, c.b, c.c)
		if !(math.Abs(offset-c.offset) <= 1e-12 && math.Abs(logAmp-c.logAmp) <= 1e-12) {
			t.Errorf("%s: parabolicPeak(%g, %g, %g) = %g, %g, want %g, %g", c.name, c.a, c.b, c.c, offset, logAmp, c.offset, c.logAmp)
		}
	}
}

func TestFromPCMFindsANoteAtMinHz(t *testing.T) {
	notes, err := FromPCM(synth([]tone{{69, 500}}, 44100, false), 44100, PCMOptions{MinHz: MIDIHz(69)})
	if err != nil {
		t.Fatal(err)
	}
	if pitched(notes) == 0 || slices.ContainsFunc(notes, func(n Note) bool { return n.MIDI != Rest && n.MIDI != 69 }) {
		t.Errorf("A4 with MinHz at A4: %v, want only A4: the range includes MinHz", notes)
	}
}

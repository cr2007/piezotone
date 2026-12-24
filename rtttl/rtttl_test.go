package rtttl

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cr2007/piezotone"
)

const specExampleJingleBell = "JingleBell:d=8,o=5,b=112:32p,a,a,4a,a,a,4a,a,c6,f.,16g,2a,a#,a#,a#.,16a#,a#,a,a.,16a,a,g,g,a,4g,4c6"

func jingleNotes() []piezotone.Note {
	const r = piezotone.Rest
	steps := [][2]int{{r, 1}, {81, 4}, {81, 4}, {81, 8}, {81, 4}, {81, 4}, {81, 8}, {81, 4}, {84, 4}, {77, 6},
		{79, 2}, {81, 16}, {82, 4}, {82, 4}, {82, 6}, {82, 2}, {82, 4}, {81, 4}, {81, 6}, {81, 2}, {81, 4},
		{79, 4}, {79, 4}, {81, 4}, {79, 8}, {84, 8}}
	whole := 4 * time.Minute / 112
	var out []piezotone.Note
	var t time.Duration
	for _, s := range steps {
		d := whole * time.Duration(s[1]) / 32
		out = append(out, piezotone.Note{MIDI: s[0], Start: t, Duration: d})
		t += d
	}
	return out
}

func TestEncodeSpecExample(t *testing.T) {
	for _, bpm := range []int{112, 0} {
		got, warns := Encode(jingleNotes(), Options{Name: "JingleBell", BPM: bpm})
		if got != specExampleJingleBell || len(warns) != 0 {
			t.Errorf("BPM %d (0 must find 112): Encode =\n%q, want\n%q, warnings %q", bpm, got, specExampleJingleBell, warns)
		}
	}
}

func TestEncodeFoldsTheLowNoteAndCutsTheName(t *testing.T) {
	notes := []piezotone.Note{{MIDI: 36, Duration: 535 * time.Millisecond}, {MIDI: 105, Start: 535 * time.Millisecond, Duration: 4 * time.Second}}
	got, warns := Encode(notes, Options{Name: "a:very:long name", BPM: 112})
	if want := "averylong :d=4,o=7,b=112:c4,1a.,a."; got != want || len(warns) != 2 {
		t.Errorf("Encode = %q, want %q, warnings %q", got, want, warns)
	}
}

func TestEncodeCutsTheNameBeforeALetterThatDoesNotFit(t *testing.T) {
	got, _ := Encode([]piezotone.Note{{MIDI: 69, Duration: time.Second}}, Options{Name: "Ölçüğüm", BPM: 112})
	if name, _, _ := strings.Cut(got, ":"); name != "Ölçüğ" {
		t.Errorf("name %q, want %q: the 10-byte limit cuts the second ü in half", name, "Ölçüğ")
	}
}

func TestEncodeLongNotePlaysAgainForEachPiece(t *testing.T) {
	notes := []piezotone.Note{{MIDI: 81, Duration: 7 * time.Second}}
	if got, _ := Encode(notes, Options{BPM: 112}); got != "piezotone:d=1,o=5,b=112:a.,a.,4a" {
		t.Errorf("Encode = %q, want two dotted whole notes and a quarter: RTTTL has no tie", got)
	}
}

func TestEncodeShortLowNotesDoNotMoveALongMainNote(t *testing.T) {
	ms := time.Millisecond
	notes := []piezotone.Note{
		{MIDI: 72, Duration: 4000 * ms},
		{MIDI: 36, Start: 4000 * ms, Duration: 100 * ms},
		{MIDI: 38, Start: 4100 * ms, Duration: 100 * ms},
		{MIDI: 40, Start: 4200 * ms, Duration: 100 * ms},
	}
	got, warns := Encode(notes, Options{BPM: 112})
	if strings.Contains(got, "c7") || len(warns) != 1 || !strings.HasPrefix(warns[0], "moved 3 note(s)") {
		t.Errorf("4 s C5 then 300 ms of C2 D2 E2 = %s %q; want the C5 in octave 5 and only the 3 low notes folded up", got, warns)
	}
}

func TestEncodeDoesNotMoveAMelodyThatIsMostlyInRange(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	const lowestInRange, highestInRange = 12 * (MinOctave + 1), 12*(MaxOctave+2) - 1
	for trial := range 500 {
		var notes []piezotone.Note
		var inRange, out, at time.Duration
		for range 1 + r.IntN(12) {
			m, d := r.IntN(128), time.Duration(5+r.IntN(400))*time.Millisecond
			if m >= lowestInRange && m <= highestInRange {
				inRange += d
			} else {
				out += d
			}
			notes = append(notes, piezotone.Note{MIDI: m, Start: at, Duration: d})
			at += d
		}
		if inRange <= out {
			continue
		}
		if _, warns := Encode(notes, Options{BPM: 112}); slices.ContainsFunc(warns, func(w string) bool { return strings.HasPrefix(w, "moved the melody") }) {
			t.Fatalf("trial %d: %v of %v is in octaves %d to %d, but Encode warns %q; only the notes out of range may move", trial, inRange, inRange+out, MinOctave, MaxOctave, warns)
		}
	}
}

func TestEncodeNameStaysValidUTF8(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	letters := []rune("aZ:éçüğ€中\U0001F600")
	for range 1000 {
		name := make([]rune, r.IntN(14))
		for i := range name {
			name[i] = letters[r.IntN(len(letters))]
		}
		tune, _ := Encode(nil, Options{Name: string(name)})
		if head, _, _ := strings.Cut(tune, ":"); !utf8.ValidString(head) || len(head) > 10 {
			t.Fatalf("name %q gives %q: want valid UTF-8 of at most 10 bytes", string(name), head)
		}
	}
}

// hugeMIDI is a MIDI value far out of range: 2^34, or 2^29-1 where int
// has 32 bits, so that sums with it fit in an int.
const hugeMIDI = min(1<<34, math.MaxInt>>2)

func TestEncodeMovesAHugeNoteInOneStep(t *testing.T) {
	for _, m := range []int{hugeMIDI, -hugeMIDI} {
		start := time.Now()
		tune, _ := Encode([]piezotone.Note{{MIDI: m, Duration: time.Second}}, Options{BPM: 60})
		if took := time.Since(start); took > time.Second || strings.ContainsAny(tune[strings.LastIndex(tune, ":"):], "0123") {
			t.Errorf("MIDI %d: %q in %v; want octaves 4 to 7 at once, not one octave per loop step", m, tune, took)
		}
	}
}

func TestEncodeNameOfContinuationBytesOnlyIsEmpty(t *testing.T) {
	tune, _ := Encode(nil, Options{Name: strings.Repeat("\x80", 12)})
	if head, _, _ := strings.Cut(tune, ":"); head != "" {
		t.Errorf("name %q, want an empty name: no letter starts in the first 10 bytes", head)
	}
}

func TestEncodeNameDropsControlCharacters(t *testing.T) {
	for _, c := range []struct{ name, want string }{
		{"a\x1b[8m\nb\u0085", "a[8mb"},
		{"x\xc2:\x85y", "xy"},
		{"x\xc2\x01\x85y", "xy"},
		{"x\xc2\xc2\x01\x85\x85y", "xy"},
	} {
		tune, _ := Encode(nil, Options{Name: c.name})
		if head, _, _ := strings.Cut(tune, ":"); head != c.want {
			t.Errorf("name %q gives %q, want %q: a control character in a file name must not reach the terminal, also not one that two bytes form after a removal", c.name, head, c.want)
		}
	}
}

func TestEncodePicksTheTempo(t *testing.T) {
	ms := time.Millisecond
	for _, c := range []struct {
		name string
		d    time.Duration
		want string
	}{
		{"of tempos that fit equally well, the slowest wins", 2400 * ms, "piezotone:d=4,o=4,b=25:a"},
		{"one token beats two tokens that fit 0.2 ms better", 425 * ms, "piezotone:d=1,o=4,b=565:a"},
	} {
		if got, _ := Encode([]piezotone.Note{{MIDI: 69, Duration: c.d}}, Options{}); got != c.want {
			t.Errorf("%s: %v gives %q, want %q", c.name, c.d, got, c.want)
		}
	}
}

func TestEncodeNoteLengths(t *testing.T) {
	ms := time.Millisecond
	for _, c := range []struct {
		name string
		d    time.Duration
		want string
	}{
		{"a dotted whole note is one token", 3600 * ms, "piezotone:d=1,o=4,b=100:a."},
		{"halfway between a whole and a dotted whole note, the token has no dot", 3000 * ms, "piezotone:d=1,o=4,b=100:a"},
	} {
		if got, _ := Encode([]piezotone.Note{{MIDI: 69, Duration: c.d}}, Options{BPM: 100}); got != c.want {
			t.Errorf("%s: %v at 100 BPM gives %q, want %q", c.name, c.d, got, c.want)
		}
	}
}

func TestEncodeMovesTheMelodyByItsMedian(t *testing.T) {
	notes := func(midi ...int) []piezotone.Note {
		var out []piezotone.Note
		for i, m := range midi {
			out = append(out, piezotone.Note{MIDI: m, Start: time.Duration(i) * time.Second, Duration: time.Second})
		}
		return out
	}
	for _, c := range []struct {
		name  string
		notes []piezotone.Note
		want  string
		warns []string
	}{
		{"a melody mostly below the range moves as a whole", notes(50, 58, 62), "piezotone:d=4,o=4,b=60:d,a#,d5", []string{"moved the melody by +1 octave(s) into octaves 4 to 7"}},
		{"with an even split, the lower note is the median", notes(36, 72), "piezotone:d=4,o=4,b=60:c,c7", []string{"moved the melody by +2 octave(s) into octaves 4 to 7"}},
	} {
		if got, warns := Encode(c.notes, Options{BPM: 60}); got != c.want || !slices.Equal(warns, c.warns) {
			t.Errorf("%s: Encode = %q, %q; want %q, %q", c.name, got, warns, c.want, c.warns)
		}
	}
}

func TestMostCommonTakesTheSmallestOfEqualCounts(t *testing.T) {
	var count [33]int
	count[8], count[4], count[16] = 2, 2, 1
	if got := mostCommon(count[:], 0, 0); got != 4 {
		t.Fatalf("mostCommon = %d, want 4: of equal counts the smallest wins", got)
	}
}

// oldMostCommonLengthAndOctave is the mostCommonLengthAndOctave that counts
// in maps, the reference for [mostCommonLengthAndOctave].
func oldMostCommonLengthAndOctave(toks []token) (dur, oct int) {
	durs, octs := map[int]int{}, map[int]int{}
	for _, t := range toks {
		durs[t.dur]++
		if t.midi != piezotone.Rest {
			octs[octave(t.midi)]++
		}
	}
	return oldMostCommon(durs, 4), oldMostCommon(octs, 6)
}

// oldMostCommon is the mostCommon that counts in a map, the reference for
// [mostCommon].
func oldMostCommon(count map[int]int, def int) int {
	best, n := def, 0
	for k, c := range count {
		moreCommon := c > n
		tieWithSmaller := c == n && k < best
		if moreCommon || tieWithSmaller {
			best, n = k, c
		}
	}
	return best
}

func TestMostCommonLengthAndOctaveMatchesTheOldCode(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	durs := []int{1, 2, 4, 8, 16, 32}
	for trial := range 20000 {
		toks := make([]token, r.IntN(12))
		for i := range toks {
			toks[i] = token{midi: r.IntN(128), dur: durs[r.IntN(len(durs))]}
			if r.IntN(5) == 0 {
				toks[i].midi = piezotone.Rest
			}
		}
		gotDur, gotOct := mostCommonLengthAndOctave(toks)
		wantDur, wantOct := oldMostCommonLengthAndOctave(toks)
		if gotDur != wantDur || gotOct != wantOct {
			t.Fatalf("trial %d: %v gives length %d, octave %d; want %d, %d", trial, toks, gotDur, gotOct, wantDur, wantOct)
		}
	}
}

func TestMoveIntoRangeMatchesTheOldCode(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	for trial := range 20000 {
		var notes []piezotone.Note
		for range r.IntN(10) {
			n := piezotone.Note{MIDI: r.IntN(200) - 40, Duration: time.Duration(r.IntN(3000)) * time.Millisecond}
			switch r.IntN(8) {
			case 0:
				n.MIDI = piezotone.Rest
			case 1:
				n.MIDI = int(r.Int64()) >> r.IntN(64)
			case 2:
				n.Duration = time.Duration(r.Int64() >> r.IntN(64))
			}
			notes = append(notes, n)
		}
		checkMoveIntoRangeMatchesTheOldCode(t, trial, notes)
	}
}

// checkMoveIntoRangeMatchesTheOldCode fails t when [moveIntoRange] and
// [oldMoveIntoRange] give different notes or warnings for notes.
func checkMoveIntoRangeMatchesTheOldCode(t *testing.T, trial int, notes []piezotone.Note) {
	t.Helper()
	got, gotWarns := moveIntoRange(notes)
	want, wantWarns := oldMoveIntoRange(notes)
	if !slices.Equal(got, want) || !slices.Equal(gotWarns, wantWarns) {
		t.Fatalf("trial %d: moveIntoRange(%v) = %v %q; the old code gives %v %q", trial, notes, got, gotWarns, want, wantWarns)
	}
}

// oldMoveIntoRange is the octave part of Encode before the octave rule moved
// to internal/octaverule. It returns the MIDI note of each note and the warnings.
func oldMoveIntoRange(notes []piezotone.Note) ([]int, []string) {
	// Step 1: Move the melody by the octaves of its median.
	var warns []string
	shift := 0
	if med, ok := oldWeightedMedianMIDI(notes); ok {
		shift = oldOctavesIntoRange(med)
	}
	if shift != 0 {
		warns = append(warns, fmt.Sprintf("moved the melody by %+d octave(s) into octaves %d to %d", shift, MinOctave, MaxOctave))
	}
	// Step 2: Fold each note that is still out of range.
	var out []int
	folded := 0
	for _, n := range notes {
		m := n.MIDI
		if m != piezotone.Rest {
			m += 12 * shift
			if fold := oldOctavesIntoRange(m); fold != 0 {
				m += 12 * fold
				folded++
			}
		}
		out = append(out, m)
	}
	if folded > 0 {
		warns = append(warns, fmt.Sprintf("moved %d note(s) by octaves into octaves %d to %d", folded, MinOctave, MaxOctave))
	}
	return out, warns
}

// oldOctavesIntoRange is the old octavesIntoRange of rtttl.
func oldOctavesIntoRange(m int) int {
	const lowestInRange, highestInRange = 12 * (MinOctave + 1), 12*(MaxOctave+2) - 1
	switch {
	case m < lowestInRange:
		return (lowestInRange - m + 11) / 12
	case m > highestInRange:
		return -((m - highestInRange + 11) / 12)
	}
	return 0
}

// oldWeightedMedianMIDI is the old weightedMedianMIDI of rtttl.
func oldWeightedMedianMIDI(notes []piezotone.Note) (int, bool) {
	var pitched []piezotone.Note
	var total time.Duration
	for _, n := range notes {
		if n.MIDI != piezotone.Rest {
			pitched = append(pitched, n)
			total += n.Duration
		}
	}
	slices.SortStableFunc(pitched, func(a, b piezotone.Note) int { return a.MIDI - b.MIDI })
	var acc time.Duration
	for _, n := range pitched {
		if acc += n.Duration; 2*acc >= total {
			return n.MIDI, true
		}
	}
	return 0, false
}

func TestEncodeCutsTheMelodyAtMaxMelody(t *testing.T) {
	long := []piezotone.Note{{MIDI: 69, Duration: piezotone.MaxMelody + time.Hour}}
	exact := []piezotone.Note{{MIDI: 69, Duration: piezotone.MaxMelody}}
	got, warns := Encode(long, Options{BPM: 25})
	want, wantWarns := Encode(exact, Options{BPM: 25})
	if got != want || len(warns) != len(wantWarns)+1 || !strings.Contains(warns[len(warns)-1], "24 h") {
		t.Errorf("a 25 h note gave %d bytes and warnings %q; want the %d bytes of a 24 h note and a warning about 24 h", len(got), warns, len(want))
	}
}

func TestEncodeSlowsABPMAboveTheFastestTempo(t *testing.T) {
	got, warns := Encode([]piezotone.Note{{MIDI: 69, Duration: time.Second}}, Options{BPM: 10000})
	if !strings.Contains(got, ",b=900:") || len(warns) != 1 {
		t.Errorf("BPM 10000 gave %q and warnings %q; want b=900 and one warning", got, warns)
	}
	got, warns = Encode([]piezotone.Note{{MIDI: 69, Duration: time.Second}}, Options{BPM: 900})
	if !strings.Contains(got, ",b=900:") || len(warns) != 0 {
		t.Errorf("BPM 900 gave %q and warnings %q; want b=900 and no warning: 900 is the fastest tempo", got, warns)
	}
}

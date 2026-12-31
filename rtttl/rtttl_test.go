package rtttl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cr2007/piezotone"
)

func TestEncodeSpecExample(t *testing.T) {
	const want = "JingleBell:d=8,o=5,b=112:32p,a,a,4a,a,a,4a,a,c6,f.,16g,2a,a#,a#,a#.,16a#,a#,a,a.,16a,a,g,g,a,4g,4c6"
	const r, whole = piezotone.Rest, 4 * time.Minute / 112
	var notes []piezotone.Note
	for _, keyAnd32nds := range [][2]int{{r, 1}, {81, 4}, {81, 4}, {81, 8}, {81, 4}, {81, 4}, {81, 8}, {81, 4}, {84, 4}, {77, 6},
		{79, 2}, {81, 16}, {82, 4}, {82, 4}, {82, 6}, {82, 2}, {82, 4}, {81, 4}, {81, 6}, {81, 2}, {81, 4},
		{79, 4}, {79, 4}, {81, 4}, {79, 8}, {84, 8}} {
		notes = append(notes, piezotone.Note{MIDI: keyAnd32nds[0], Duration: whole * time.Duration(keyAnd32nds[1]) / 32})
	}
	for _, bpm := range []int{112, 0} {
		if got, warns := Encode(notes, Options{Name: "JingleBell", BPM: bpm}); got != want || len(warns) != 0 {
			t.Errorf("BPM %d (0 must find 112): Encode =\n%q, want\n%q, warnings %q", bpm, got, want, warns)
		}
	}
}

func TestEncode(t *testing.T) {
	type note struct{ midi, ms int }
	for _, c := range []struct {
		rule  string
		notes []note
		o     Options
		want  string
		warns []string
	}{
		{"a low note folds up, and the name loses its colons and its end", []note{{36, 535}, {105, 4000}}, Options{Name: "a:very:long name", BPM: 112}, "averylong :d=4,o=7,b=112:c4,1a.,a.", []string{"cut the name to \"averylong \": the limit is 10 bytes", "moved 1 note(s) by octaves into octaves 4 to 7"}},
		{"short low notes fold up and do not move a long main note", []note{{72, 4000}, {36, 100}, {38, 100}, {40, 100}}, Options{BPM: 112}, "piezotone:d=32,o=4,b=112:1c5.,4c5.,c.,d.,e.", []string{"moved 3 note(s) by octaves into octaves 4 to 7"}},
		{"a melody mostly below the range moves as a whole", []note{{50, 1000}, {58, 1000}, {62, 1000}}, Options{BPM: 60}, "piezotone:d=4,o=4,b=60:d,a#,d5", []string{"moved the melody by +1 octave(s) into octaves 4 to 7"}},
		{"with an even split, the lower note is the median", []note{{36, 1000}, {72, 1000}}, Options{BPM: 60}, "piezotone:d=4,o=4,b=60:c,c7", []string{"moved the melody by +2 octave(s) into octaves 4 to 7"}},
		{"RTTTL has no tie: a long note plays again for each piece", []note{{81, 7000}}, Options{BPM: 112}, "piezotone:d=1,o=5,b=112:a.,a.,4a", nil},
		{"of tempos that fit equally well, the slowest wins", []note{{69, 2400}}, Options{}, "piezotone:d=4,o=4,b=25:a", nil},
		{"one token beats two tokens that fit 0.2 ms better", []note{{69, 425}}, Options{}, "piezotone:d=1,o=4,b=565:a", nil},
		{"a dotted whole note is one token", []note{{69, 3600}}, Options{BPM: 100}, "piezotone:d=1,o=4,b=100:a.", nil},
		{"halfway between a whole and a dotted whole note, the token has no dot", []note{{69, 3000}}, Options{BPM: 100}, "piezotone:d=1,o=4,b=100:a", nil},
		{"a tempo far below the slowest tempo goes up to 25", []note{{69, 1000}}, Options{BPM: 1}, "piezotone:d=16,o=4,b=25:a.", []string{"set the tempo to 25 BPM: 1 is slower than the slowest tempo"}},
		{"a tempo just below the slowest tempo goes up to 25", []note{{69, 1000}}, Options{BPM: 24}, "piezotone:d=16,o=4,b=25:a.", []string{"set the tempo to 25 BPM: 24 is slower than the slowest tempo"}},
		{"the slowest tempo stays", []note{{69, 1000}}, Options{BPM: 25}, "piezotone:d=16,o=4,b=25:a.", nil},
		{"a tempo above the fastest tempo goes down to 900", []note{{69, 1000}}, Options{BPM: 10000}, "piezotone:d=1,o=4,b=900:a.,a.,2a.", []string{"set the tempo to 900 BPM: 10000 is faster than the fastest tempo"}},
		{"the fastest tempo stays", []note{{69, 1000}}, Options{BPM: 900}, "piezotone:d=1,o=4,b=900:a.,a.,2a.", nil},
		{"the 10-byte limit cuts before the second ü, not in it", nil, Options{Name: "Ölçüğüm"}, "Ölçüğ:d=4,o=6,b=25:", []string{"cut the name to \"Ölçüğ\": the limit is 10 bytes"}},
		{"no letter starts in the first 10 bytes of the name", nil, Options{Name: strings.Repeat("\x80", 12)}, ":d=4,o=6,b=25:", []string{"cut the name to \"\": the limit is 10 bytes"}},
		{"a control character in a file name does not reach the terminal", nil, Options{Name: "a\x1b[8m\nb\u0085"}, "a[8mb:d=4,o=6,b=25:", nil},
		{"a C1 control that two bytes form after a removed colon goes too", nil, Options{Name: "x\xc2:\x85y"}, "xy:d=4,o=6,b=25:", nil},
		{"a C1 control that two bytes form after a removed C0 goes too", nil, Options{Name: "x\xc2\x01\x85y"}, "xy:d=4,o=6,b=25:", nil},
		{"two C1 controls that form after a removal go too", nil, Options{Name: "x\xc2\xc2\x01\x85\x85y"}, "xy:d=4,o=6,b=25:", nil},
	} {
		var notes []piezotone.Note
		for _, n := range c.notes {
			notes = append(notes, piezotone.Note{MIDI: n.midi, Duration: time.Duration(n.ms) * time.Millisecond})
		}
		if got, warns := Encode(notes, c.o); got != c.want || !slices.Equal(warns, c.warns) {
			t.Errorf("%s: Encode = %q, %q; want %q, %q", c.rule, got, warns, c.want, c.warns)
		}
	}
}

// c4 and b7 are the MIDI keys of the lowest and the highest RTTTL note: the
// octaves are 4 to 7, and the A of octave 4 is 440 Hz (MIDI 69).
const c4, b7 = 60, 107

func TestEncodeDoesNotMoveAMelodyThatIsMostlyInRange(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for trial := range 500 {
		var notes []piezotone.Note
		var inRange, all time.Duration
		for range 1 + r.IntN(12) {
			m, d := r.IntN(128), time.Duration(5+r.IntN(400))*time.Millisecond
			notes = append(notes, piezotone.Note{MIDI: m, Duration: d})
			all += d
			if m >= c4 && m <= b7 {
				inRange += d
			}
		}
		if inRange <= all-inRange {
			continue
		}
		if _, warns := Encode(notes, Options{BPM: 112}); strings.Contains(fmt.Sprint(warns), "moved the melody") {
			t.Fatalf("trial %d: %v of %v is in octaves 4 to 7, but Encode warns %q; only the notes out of range may move", trial, inRange, all, warns)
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
	for _, k := range slices.Sorted(maps.Keys(count)) {
		if count[k] > n {
			best, n = k, count[k]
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
	for range 20000 {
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
		checkMoveIntoRangeMatchesTheOldCode(t, notes)
	}
}

// checkMoveIntoRangeMatchesTheOldCode fails t when [moveIntoRange] and
// [oldMoveIntoRange] give different notes or warnings for notes.
func checkMoveIntoRangeMatchesTheOldCode(t *testing.T, notes []piezotone.Note) {
	t.Helper()
	got, gotWarns := moveIntoRange(notes)
	want, wantWarns := oldMoveIntoRange(notes)
	if !slices.Equal(got, want) || !slices.Equal(gotWarns, wantWarns) {
		t.Fatalf("moveIntoRange(%v) = %v %q; the old code gives %v %q", notes, got, gotWarns, want, wantWarns)
	}
}

// oldMoveIntoRange is the octave part of Encode before the octave rule moved
// to internal/octaverule. It returns the MIDI note of each note and the warnings.
func oldMoveIntoRange(notes []piezotone.Note) ([]int, []string) {
	shift, folded := oldOctavesIntoRange(oldWeightedMedianMIDI(notes)), 0
	var out []int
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
	return out, octaveWarnings(shift, folded)
}

// octaveWarnings returns the warnings for a melody that moved by shift
// octaves and for the folded notes that then moved on their own.
func octaveWarnings(shift, folded int) []string {
	var warns []string
	if shift != 0 {
		warns = append(warns, fmt.Sprintf("moved the melody by %+d octave(s) into octaves 4 to 7", shift))
	}
	if folded > 0 {
		warns = append(warns, fmt.Sprintf("moved %d note(s) by octaves into octaves 4 to 7", folded))
	}
	return warns
}

// oldOctavesIntoRange is the old octavesIntoRange of rtttl.
func oldOctavesIntoRange(m int) int {
	switch {
	case m < c4:
		return (c4 - m + 11) / 12
	case m > b7:
		return -((m - b7 + 11) / 12)
	}
	return 0
}

// oldWeightedMedianMIDI is the old weightedMedianMIDI of rtttl. Without a
// pitched note it returns c4, which is in range, so that nothing moves.
func oldWeightedMedianMIDI(notes []piezotone.Note) int {
	pitched := slices.DeleteFunc(slices.Clone(notes), func(n piezotone.Note) bool { return n.MIDI == piezotone.Rest })
	slices.SortStableFunc(pitched, func(a, b piezotone.Note) int { return a.MIDI - b.MIDI })
	var total, acc time.Duration
	for _, n := range pitched {
		total += n.Duration
	}
	for _, n := range pitched {
		if acc += n.Duration; 2*acc >= total {
			return n.MIDI
		}
	}
	return c4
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

// rtttlToken is one note of the RTTTL specification: the length, a rest or a
// key with its octave, and a dot.
var rtttlToken = regexp.MustCompile(`^(?:1|2|4|8|16|32)?(?:p|([acdfg]#|[a-g])([4-7]?))\.?$`)

// rtttlKeys returns the MIDI key of each note of tune, or [piezotone.Rest]
// for a rest. It fails t when tune is not valid RTTTL.
func rtttlKeys(t *testing.T, tune string) []int {
	t.Helper()
	// Step 1: Read the header.
	parts := strings.Split(tune, ":")
	if len(parts) != 3 {
		t.Fatalf("%q has %d sections, want 3", tune, len(parts))
	}
	var dur, defaultOctave, bpm int
	if _, err := fmt.Sscanf(parts[1], "d=%d,o=%d,b=%d", &dur, &defaultOctave, &bpm); err != nil {
		t.Fatalf("header of %q: %v", tune, err)
	}
	if parts[2] == "" {
		return nil
	}
	// Step 2: Read the notes.
	pitchClasses := []string{"c", "c#", "d", "d#", "e", "f", "f#", "g", "g#", "a", "a#", "b"}
	var keys []int
	for tok := range strings.SplitSeq(parts[2], ",") {
		m := rtttlToken.FindStringSubmatch(tok)
		if m == nil {
			t.Fatalf("token %q in %q is not an RTTTL note", tok, tune)
		}
		key, octave := piezotone.Rest, defaultOctave
		if m[2] != "" {
			octave = int(m[2][0] - '0')
		}
		if m[1] != "" {
			key = 12*(octave+1) + slices.Index(pitchClasses, m[1])
		}
		keys = append(keys, key)
	}
	return keys
}

// TestEncodeMatchesTheLeanModel replays testdata/lean-encode.jsonl, which
// `lean --run docs/lean/Piezotone.lean` writes from the Lean model of the
// octave rule of Encode (docs/adr/0007): the shift, the fold count and the
// key of each note. Each note is one token at 125 BPM.
func TestEncodeMatchesTheLeanModel(t *testing.T) {
	vectors, err := os.ReadFile("testdata/lean-encode.jsonl")
	if n := bytes.Count(vectors, []byte("\n")); err != nil || n < 494 {
		t.Fatalf("%d vectors, %v; want the full grid: run lean --run docs/lean/Piezotone.lean", n, err)
	}
	for line := range bytes.Lines(vectors) {
		var v struct {
			MIDI, MS      []int
			Shift, Folded int
			Key           []int
		}
		if err := json.Unmarshal(line, &v); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		notes := make([]piezotone.Note, len(v.MIDI))
		for i, m := range v.MIDI {
			notes[i] = piezotone.Note{MIDI: m, Duration: time.Duration(v.MS[i]) * time.Millisecond}
		}
		got, warns := Encode(notes, Options{Name: "lean", BPM: 125})
		wantWarns := octaveWarnings(v.Shift, v.Folded)
		if keys := rtttlKeys(t, got); !slices.Equal(keys, v.Key) || !slices.Equal(warns, wantWarns) {
			t.Errorf("vector %+v: Encode gave %q (keys %v) and %q; the Lean model gives keys %v and %q", v, got, keys, warns, v.Key, wantWarns)
		}
	}
}

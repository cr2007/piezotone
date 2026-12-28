package opendisplay

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cr2007/piezotone"
)

// parseMelody reads the melody notation m back into steps. It is written
// apart from [Melody], as the reference for its note names.
func parseMelody(m string) ([]Step, error) {
	semis := map[byte]int{'C': 0, 'D': 2, 'E': 4, 'F': 5, 'G': 7, 'A': 9, 'B': 11}
	var out []Step
	for tok := range strings.FieldsSeq(m) {
		name, msText, ok := strings.Cut(tok, ":")
		ms, err := strconv.Atoi(msText)
		if !ok || err != nil || ms < UnitMS || ms > MaxNoteMS || ms%UnitMS != 0 {
			return nil, fmt.Errorf("bad length in %q", tok)
		}
		if name == "R" {
			out = append(out, Step{Rest: true, MS: ms})
			continue
		}
		semi, ok := semis[name[0]]
		if !ok {
			return nil, fmt.Errorf("bad note %q", tok)
		}
		rest := name[1:]
		switch {
		case strings.HasPrefix(rest, "#"):
			semi, rest = semi+1, rest[1:]
		case strings.HasPrefix(rest, "b"):
			semi, rest = semi-1, rest[1:]
		}
		quarter := strings.HasSuffix(rest, "+")
		oct, err := strconv.Atoi(strings.TrimSuffix(rest, "+"))
		if err != nil {
			return nil, fmt.Errorf("bad octave in %q", tok)
		}
		idx := 6 + 24*oct + 2*semi
		if quarter {
			idx++
		}
		out = append(out, Step{Index: idx, MS: ms})
	}
	return out, nil
}

// checkPlayable fails t when the melody m does not read back as notes, or
// when it does not fit one sealed frame of the buzzer.
func checkPlayable(t *testing.T, m string, notes []Step) {
	t.Helper()
	steps, err := parseMelody(m)
	if err != nil {
		t.Fatalf("parseMelody(%q): %v", m, err)
	}
	if len(steps) > MaxNotesSealed {
		t.Errorf("%d steps, more than %d", len(steps), MaxNotesSealed)
	}
	if !slices.Equal(steps, notes) {
		t.Fatalf("steps %v, want %v", steps, notes)
	}
	total := 0
	for i, s := range steps {
		if !s.Rest && (s.Index < MinIndex || s.Index > MaxIndex) {
			t.Errorf("step %d: index %d outside %d to %d", i, s.Index, MinIndex, MaxIndex)
		}
		total += s.MS
	}
	if total > MaxPlayMS {
		t.Errorf("melody plays %d ms, more than %d", total, MaxPlayMS)
	}
}

func TestMelodyNamesRoundTrip(t *testing.T) {
	for i := MinIndex; i <= MaxIndex; i++ {
		n := []Step{{Index: i, MS: 100}}
		checkPlayable(t, Melody(n), n)
	}
}

func TestMIDIIndexIsTheNearestIndex(t *testing.T) {
	for m := 60; m < 128; m++ {
		if got := int(math.Round(24 * math.Log2(piezotone.MIDIHz(m)/13.75))); got != MIDIIndex(m) {
			t.Errorf("MIDI %d: nearest index to its frequency %d, MIDIIndex %d", m, got, MIDIIndex(m))
		}
	}
}

func TestFitMapsMIDINotesToSteps(t *testing.T) {
	var notes []piezotone.Note
	var start time.Duration
	for _, s := range [][2]int{{79, 250}, {72, 250}, {74, 250}, {piezotone.Rest, 250}, {76, 500}, {76, 250}} {
		d := time.Duration(s[1]) * time.Millisecond
		notes = append(notes, piezotone.Note{MIDI: s[0], Start: start, Duration: d})
		start += d
	}
	got, warns := Fit(notes, FitOptions{})
	if m := Melody(got); m != "G5:250 C5:250 D5:250 R:250 E5:495 R:5 E5:250" || len(warns) != 0 {
		t.Errorf("MIDI lead: the two E5 must get a 5 ms gap. Melody = %q, warnings %q", m, warns)
	}
	got, warns = Fit([]piezotone.Note{{MIDI: 48, Duration: 500 * time.Millisecond}, {MIDI: 43, Start: 500 * time.Millisecond, Duration: 500 * time.Millisecond}}, FitOptions{})
	if m := Melody(got); m != "C6:500 G5:500" || len(warns) != 1 {
		t.Errorf("bass at C3 and G2 must move up three octaves. Melody = %q, warnings %q", m, warns)
	}
}

func TestMelodyWritesNameAndLength(t *testing.T) {
	got := Melody([]Step{{Index: 120, MS: 200}, {Rest: true, MS: 50}, {Index: 117, MS: 5}, {Index: 128, MS: 1275}})
	want := "A4:200 R:50 G4+:5 C#5:1275"
	if got != want {
		t.Errorf("Melody = %q, want %q", got, want)
	}
}

func TestFit(t *testing.T) {
	r := func(ms int) Step { return Step{Rest: true, MS: ms} }
	n := func(i, ms int) Step { return Step{Index: i, MS: ms} }
	tests := []struct {
		name  string
		in    []Step
		o     FitOptions
		want  []Step
		warns int
	}{
		{"unchanged", []Step{n(120, 200), r(100), n(144, 300)}, FitOptions{}, []Step{n(120, 200), r(100), n(144, 300)}, 0},
		{"trim rests at the ends", []Step{r(300), n(120, 200), r(100)}, FitOptions{}, []Step{n(120, 200)}, 0},
		{"melody moves up one octave", []Step{n(96, 100), n(100, 100), n(140, 100)}, FitOptions{}, []Step{n(120, 100), n(124, 100), n(164, 100)}, 1},
		{"one note folds", []Step{n(120, 100), n(124, 100), n(240, 100)}, FitOptions{}, []Step{n(120, 100), n(124, 100), n(216, 100)}, 1},
		{"a short low note folds and does not move the melody", []Step{n(112, 400), n(114, 400), n(116, 400), n(68, 100)}, FitOptions{}, []Step{n(136, 400), n(138, 400), n(140, 395), r(5), n(140, 100)}, 2},
		{"boundaries 12, 13, 31 round to 10, 15, 30", []Step{n(120, 12), n(122, 1), n(124, 18)}, FitOptions{}, []Step{n(120, 10), n(122, 5), n(124, 15)}, 0},
		{"drop a note shorter than the grid", []Step{n(120, 11), n(122, 1), n(124, 18)}, FitOptions{}, []Step{n(120, 10), n(124, 20)}, 1},
		{"merge rests", []Step{n(120, 100), r(50), r(50), n(122, 100)}, FitOptions{}, []Step{n(120, 100), r(100), n(122, 100)}, 0},
		{"split a long note", []Step{n(120, 3000)}, FitOptions{}, []Step{n(120, 1275), n(120, 1275), n(120, 450)}, 0},
		{"repeated note gets a gap", []Step{n(120, 100), n(120, 100)}, FitOptions{}, []Step{n(120, 95), r(5), n(120, 100)}, 0},
		{"cut at max notes", []Step{n(120, 100), r(100), n(122, 100), n(124, 100)}, FitOptions{MaxNotes: 2}, []Step{n(120, 100)}, 1},
		{"cut at max time", []Step{n(120, 1000), n(122, 1000)}, FitOptions{MaxMS: 1500}, []Step{n(120, 1000), n(122, 500)}, 1},
		{"a max time between two 5 ms steps goes down to the grid", []Step{n(120, 1000)}, FitOptions{MaxMS: 7}, []Step{n(120, 5)}, 1},
		{"cut exactly at max time gives no 0 ms step", []Step{n(120, 100), n(122, 100), n(124, 100)}, FitOptions{MaxMS: 200}, []Step{n(120, 100), n(122, 100)}, 1},
		{"a 5 ms note before the same note gets no gap", []Step{n(120, 5), n(120, 100)}, FitOptions{}, []Step{n(120, 5), n(120, 100)}, 0},
		{"a median at the lowest index stays", []Step{n(MinIndex, 200)}, FitOptions{}, []Step{n(MinIndex, 200)}, 0},
		{"a median at the highest index stays", []Step{n(MaxIndex, 200)}, FitOptions{}, []Step{n(MaxIndex, 200)}, 0},
		{"only rests give no steps", []Step{r(100), r(100)}, FitOptions{}, nil, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, warns := fit(tc.in, tc.o)
			if !slices.Equal(got, tc.want) {
				t.Errorf("Fit = %v, want %v", got, tc.want)
			}
			if len(warns) != tc.warns {
				t.Errorf("warnings %q, want %d", warns, tc.warns)
			}
			checkPlayable(t, Melody(got), got)
		})
	}
}

func TestFitCutsAtMaxNotesSealed(t *testing.T) {
	var in []Step
	for i := range 300 {
		in = append(in, Step{Index: 60 + i%200, MS: 150})
	}
	got, warns := fit(in, FitOptions{})
	if len(got) != MaxNotesSealed || len(warns) == 0 {
		t.Errorf("%d notes, warnings %q", len(got), warns)
	}
	checkPlayable(t, Melody(got), got)
}

func TestFitDoesNotMoveAMelodyThatIsMostlyInRange(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	lowestInRange, highestInRange := (MinIndex+18+1)/2, (MaxIndex+18)/2
	for trial := range 500 {
		var notes []piezotone.Note
		var inRange, out time.Duration
		var at time.Duration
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
		if _, warns := Fit(notes, FitOptions{MaxNotes: math.MaxInt, MaxMS: math.MaxInt}); slices.ContainsFunc(warns, func(w string) bool { return strings.HasPrefix(w, "moved the melody") }) {
			t.Fatalf("trial %d: %v of %v is in range, but Fit warns %q; only the notes out of range may move", trial, inRange, inRange+out, warns)
		}
	}
}

// hugeMIDI is a MIDI value far out of range: 2^34, or 2^29-1 where int
// has 32 bits, so that the firmware index 2*hugeMIDI-18 fits in an int.
const hugeMIDI = min(1<<34, math.MaxInt>>2)

func TestFitMovesAHugeIndexInOneStep(t *testing.T) {
	for _, m := range []int{hugeMIDI, -hugeMIDI} {
		start := time.Now()
		steps, _ := Fit([]piezotone.Note{{MIDI: m, Duration: time.Second}}, FitOptions{})
		if took := time.Since(start); len(steps) == 0 || steps[0].Index < MinIndex || steps[0].Index > MaxIndex || took > time.Second {
			t.Errorf("MIDI %d: %v in %v; want an index in range at once, not one octave per loop step", m, steps, took)
		}
	}
}

func TestFitWarningsTellWhatChanged(t *testing.T) {
	n := func(i, ms int) Step { return Step{Index: i, MS: ms} }
	for _, c := range []struct {
		name  string
		in    []Step
		o     FitOptions
		want  []Step
		warns []string
	}{
		{"one octave below the range moves up by one", []Step{n(MinIndex-24, 100)}, FitOptions{}, []Step{n(MinIndex, 100)}, []string{"moved the melody up by 1 octave(s) into 403 to 11840 Hz"}},
		{"one octave above the range moves down by one", []Step{n(MaxIndex+24, 100)}, FitOptions{}, []Step{n(MaxIndex, 100)}, []string{"moved the melody down by 1 octave(s) into 403 to 11840 Hz"}},
		{"a cut counts each dropped piece of a long note", []Step{n(120, 1000), n(122, 3000)}, FitOptions{MaxMS: 1500}, []Step{n(120, 1000), n(122, 500)}, []string{"dropped the last 2.5 s (2 note(s)): one play holds at most 104 note(s) and 1 s"}},
		{"a cut counts the rest of a note and each later note", []Step{n(120, 2*MaxNoteMS), n(121, MaxNoteMS)}, FitOptions{MaxNotes: 1}, []Step{n(120, MaxNoteMS)}, []string{"dropped the last 2.5 s (2 note(s)): one play holds at most 1 note(s) and 30 s"}},
	} {
		if got, warns := fit(c.in, c.o); !slices.Equal(got, c.want) || !slices.Equal(warns, c.warns) {
			t.Errorf("%s: fit = %v, %q; want %v, %q", c.name, got, warns, c.want, c.warns)
		}
	}
}

func TestWarningsGiveTheFrequenciesOfTheIndexRange(t *testing.T) {
	hz := func(index int) float64 { return 13.75 * math.Pow(2, float64(index)/24) }
	want := fmt.Sprintf("%.0f to %.0f Hz", hz(MinIndex), hz(MaxIndex))
	if rangeHz != want {
		t.Errorf("rangeHz = %q, want %q, the frequencies of MinIndex and MaxIndex", rangeHz, want)
	}
}

func TestShiftIntoRangeMatchesTheOldCode(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for trial := range 20000 {
		var steps []Step
		for range r.IntN(10) {
			s := Step{Index: r.IntN(400) - 80, MS: r.IntN(2000)}
			switch r.IntN(8) {
			case 0:
				s = Step{Rest: true, MS: r.IntN(500)}
			case 1:
				s.Index = int(r.Int64()) >> r.IntN(64)
			case 2:
				s.MS = int(r.Int64()) >> r.IntN(64)
			}
			steps = append(steps, s)
		}
		checkShiftIntoRangeMatchesTheOldCode(t, trial, steps)
	}
}

// checkShiftIntoRangeMatchesTheOldCode fails t when [shiftIntoRange] and
// [oldShiftIntoRange] give different steps or warnings for steps.
func checkShiftIntoRangeMatchesTheOldCode(t *testing.T, trial int, steps []Step) {
	t.Helper()
	got, gotWarns := shiftIntoRange(slices.Clone(steps))
	want, wantWarns := oldShiftIntoRange(slices.Clone(steps))
	if !slices.Equal(got, want) || !slices.Equal(gotWarns, wantWarns) {
		t.Fatalf("trial %d: shiftIntoRange(%v) = %v %q; the old code gives %v %q", trial, steps, got, gotWarns, want, wantWarns)
	}
}

// oldShiftIntoRange is shiftIntoRange before the octave rule moved to
// internal/octaverule. It is the reference of the refactor.
func oldShiftIntoRange(notes []Step) ([]Step, []string) {
	// Step 1: Move the melody by the octaves of its median.
	var warns []string
	octaves := 0
	if med, ok := oldWeightedMedianIndex(notes); ok {
		octaves = oldOctavesIntoRange(med)
	}
	if octaves != 0 {
		dir, by := "up", octaves
		if octaves < 0 {
			dir, by = "down", -octaves
		}
		warns = append(warns, fmt.Sprintf("moved the melody %s by %d octave(s) into 403 to 11840 Hz", dir, by))
	}
	// Step 2: Fold each note that is still out of range.
	folded := 0
	var out []Step
	for _, n := range notes {
		if !n.Rest {
			n.Index += indexesPerOctave * octaves
			if fold := oldOctavesIntoRange(n.Index); fold != 0 {
				n.Index += indexesPerOctave * fold
				folded++
			}
		}
		out = append(out, n)
	}
	if folded > 0 {
		warns = append(warns, fmt.Sprintf("moved %d note(s) by octaves into 403 to 11840 Hz", folded))
	}
	return out, warns
}

// oldOctavesIntoRange is the old octavesIntoRange of opendisplay.
func oldOctavesIntoRange(index int) int {
	switch {
	case index < MinIndex:
		return (MinIndex - index + indexesPerOctave - 1) / indexesPerOctave
	case index > MaxIndex:
		return -((index - MaxIndex + indexesPerOctave - 1) / indexesPerOctave)
	}
	return 0
}

// oldWeightedMedianIndex is the old weightedMedianIndex of opendisplay as it
// ran on a 64-bit platform: it sums the durations in int64.
func oldWeightedMedianIndex(notes []Step) (int, bool) {
	var ps []Step
	var total int64
	for _, n := range notes {
		if !n.Rest {
			ps = append(ps, n)
			total += int64(n.MS)
		}
	}
	slices.SortStableFunc(ps, func(a, b Step) int { return a.Index - b.Index })
	var acc int64
	for _, n := range ps {
		if acc += int64(n.MS); 2*acc >= total {
			return n.Index, true
		}
	}
	return 0, false
}

func TestFitDropsANoteWithANegativeDuration(t *testing.T) {
	notes := []piezotone.Note{{MIDI: 81, Duration: time.Second}, {MIDI: 83, Duration: -(1<<31 + 1000) * time.Millisecond}}
	steps, _ := Fit(notes, FitOptions{MaxNotes: math.MaxInt, MaxMS: math.MaxInt})
	if len(steps) != 1 || steps[0].MS != 1000 {
		t.Errorf("Fit gives %d steps, want one of 1000 ms: the milliseconds of the second note wrap to a positive int on a 32-bit build", len(steps))
	}
}

func TestFitKeepsTheLengthOfNotesThatAreNotWholeMilliseconds(t *testing.T) {
	var notes []piezotone.Note
	const triplet, count = time.Second / 6, 600
	for i := range count {
		notes = append(notes, piezotone.Note{MIDI: 69 + i%2, Duration: triplet})
	}
	steps, _ := Fit(notes, FitOptions{MaxNotes: math.MaxInt, MaxMS: math.MaxInt})
	total := 0
	for _, s := range steps {
		total += s.MS
	}
	if want := int((count * triplet).Milliseconds()); total < want-UnitMS || total > want+UnitMS {
		t.Errorf("%d notes of 1/6 s give %d ms; want %d ms within one step: the parts below 1 ms add up", count, total, want)
	}
}

func TestFitCutsTheMelodyAtMaxMelody(t *testing.T) {
	all := FitOptions{MaxNotes: math.MaxInt, MaxMS: math.MaxInt}
	got, warns := Fit([]piezotone.Note{{MIDI: 69, Duration: piezotone.MaxMelody + time.Hour}}, all)
	want, wantWarns := Fit([]piezotone.Note{{MIDI: 69, Duration: piezotone.MaxMelody}}, all)
	if !slices.Equal(got, want) || len(warns) != len(wantWarns)+1 || !strings.Contains(warns[len(warns)-1], "24 h") {
		t.Errorf("a 25 h note gave %d steps and warnings %q; want the %d steps of a 24 h note and a warning about 24 h", len(got), warns, len(want))
	}
}

func TestSplitAndCutStopsAtTheCut(t *testing.T) {
	type result struct {
		steps []Step
		warns []string
	}
	done := make(chan result, 1)
	go func() {
		steps, warns := splitAndCut([]Step{{Index: 120, MS: math.MaxInt}}, FitOptions{MaxNotes: 1, MaxMS: math.MaxInt})
		done <- result{steps, warns}
	}()
	select {
	case r := <-done:
		wantDropped := fmt.Sprintf("(%d note(s))", (math.MaxInt-MaxNoteMS-1)/MaxNoteMS+1)
		if len(r.steps) != 1 || r.steps[0].MS != MaxNoteMS || len(r.warns) != 1 || !strings.Contains(r.warns[0], wantDropped) {
			t.Errorf("got %v and %q; want one %d ms step and a warning with %s", r.steps, r.warns, MaxNoteMS, wantDropped)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("splitAndCut still runs after 10 s: it splits the part past the cut piece by piece")
	}
}

// leanFitVector is one line of testdata/lean-fit.jsonl, which
// `lean --run docs/lean/Piezotone.lean` writes from the Lean model of Fit.
type leanFitVector struct {
	Kind          string
	MIDI, MS      []int
	Shift, Folded int
	Index, Grid   []int
	Note          int
	Pieces        []int
}

// readLeanFitVectors returns the vectors in testdata/lean-fit.jsonl.
func readLeanFitVectors(t *testing.T) []leanFitVector {
	t.Helper()
	b, err := os.ReadFile("testdata/lean-fit.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var vs []leanFitVector
	for line := range strings.Lines(string(b)) {
		var v leanFitVector
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		vs = append(vs, v)
	}
	return vs
}

// TestFitMatchesTheLeanModel replays the vectors of the Lean model of Fit
// (docs/adr/0007). An octave vector checks the shift, the fold count and
// the index of each pitched note; a 5 ms rest between the notes keeps them
// apart. A grid vector checks the length of each note on the 5 ms grid. A
// split vector checks the pieces of one long note. The limits of FitOptions
// are out of reach.
func TestFitMatchesTheLeanModel(t *testing.T) {
	vs := readLeanFitVectors(t)
	if len(vs) < 1131 {
		t.Fatalf("%d vectors, want the full grid: run lean --run docs/lean/Piezotone.lean", len(vs))
	}
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	noLimits := FitOptions{MaxNotes: 1 << 20, MaxMS: 1 << 30}
	for _, v := range vs {
		var notes []piezotone.Note
		var want []Step
		var wantWarns []string
		switch v.Kind {
		case "octave":
			for i, m := range v.MIDI {
				if i > 0 {
					notes = append(notes, piezotone.Note{MIDI: piezotone.Rest, Duration: ms(UnitMS)})
					want = append(want, Step{Rest: true, MS: UnitMS})
				}
				notes = append(notes, piezotone.Note{MIDI: m, Duration: ms(v.MS[i])})
				want = append(want, Step{Index: v.Index[i], MS: v.MS[i]})
			}
			switch {
			case v.Shift > 0:
				wantWarns = append(wantWarns, fmt.Sprintf("moved the melody up by %d octave(s) into 403 to 11840 Hz", v.Shift))
			case v.Shift < 0:
				wantWarns = append(wantWarns, fmt.Sprintf("moved the melody down by %d octave(s) into 403 to 11840 Hz", -v.Shift))
			}
			if v.Folded > 0 {
				wantWarns = append(wantWarns, fmt.Sprintf("moved %d note(s) by octaves into 403 to 11840 Hz", v.Folded))
			}
		case "grid":
			dropped := 0
			for i, d := range v.MS {
				notes = append(notes, piezotone.Note{MIDI: 69 + i, Duration: ms(d)})
				if v.Grid[i] == 0 {
					dropped++
					continue
				}
				want = append(want, Step{Index: MIDIIndex(69 + i), MS: v.Grid[i]})
			}
			if dropped > 0 {
				wantWarns = append(wantWarns, fmt.Sprintf("dropped %d note(s) shorter than %d ms", dropped, UnitMS))
			}
		case "split":
			notes = []piezotone.Note{{MIDI: 69, Duration: ms(v.Note)}}
			for _, p := range v.Pieces {
				want = append(want, Step{Index: MIDIIndex(69), MS: p})
			}
		default:
			t.Fatalf("vector %+v: unknown kind", v)
		}
		got, warns := Fit(notes, noLimits)
		if !slices.Equal(got, want) || !slices.Equal(warns, wantWarns) {
			t.Errorf("%s vector %+v: Fit gave %v and %q; the Lean model gives %v and %q", v.Kind, v, got, warns, want, wantWarns)
		}
	}
}

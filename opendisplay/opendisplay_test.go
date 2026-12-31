package opendisplay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cr2007/piezotone"
)

// noLimits is the [FitOptions] that never cuts.
var noLimits = FitOptions{MaxNotes: math.MaxInt, MaxMS: math.MaxInt}

// melodyToken is one step of the melody notation: a rest, or a note with its
// octave and "+" for a quarter tone, then the length in ms.
var melodyToken = regexp.MustCompile(`^(?:R|([ACDFG]#|[A-G])(\d+)(\+?)):(\d+)$`)

// checkPlayable fails t when the [Melody] of steps does not read back as
// steps, or when it does not fit one sealed frame of the buzzer. Its note
// names are written apart from those of Melody.
func checkPlayable(t *testing.T, steps []Step) {
	t.Helper()
	pitchClasses := []string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}
	var readBack []Step
	total := 0
	for tok := range strings.FieldsSeq(Melody(steps)) {
		// Step 1: Read the step.
		m := melodyToken.FindStringSubmatch(tok)
		if m == nil {
			t.Fatalf("token %q is not a rest or a note with its length", tok)
		}
		ms, _ := strconv.Atoi(m[4])
		s := Step{Rest: true, MS: ms}
		if m[1] != "" {
			octave, _ := strconv.Atoi(m[2])
			s = Step{Index: 6 + 24*octave + 2*slices.Index(pitchClasses, m[1]) + len(m[3]), MS: ms}
		}
		// Step 2: Check the limits of one step.
		if ms < UnitMS || ms > MaxNoteMS || ms%UnitMS != 0 {
			t.Errorf("token %q: want %d to %d ms on the %d ms grid", tok, UnitMS, MaxNoteMS, UnitMS)
		}
		if !s.Rest && (s.Index < MinIndex || s.Index > MaxIndex) {
			t.Errorf("token %q: index %d outside %d to %d", tok, s.Index, MinIndex, MaxIndex)
		}
		readBack = append(readBack, s)
		total += ms
	}
	// Step 3: Check the whole melody.
	if !slices.Equal(readBack, steps) {
		t.Errorf("the melody reads back as %v, want %v", readBack, steps)
	}
	if len(steps) > MaxNotesSealed || total > MaxPlayMS {
		t.Errorf("%d steps play %d ms; want at most %d steps and %d ms", len(steps), total, MaxNotesSealed, MaxPlayMS)
	}
}

func TestMelodyNamesRoundTrip(t *testing.T) {
	for i := MinIndex; i <= MaxIndex; i++ {
		checkPlayable(t, []Step{{Index: i, MS: 100}})
	}
}

func TestFitMapsMIDINotesToSteps(t *testing.T) {
	n := func(midi int, ms time.Duration) piezotone.Note {
		return piezotone.Note{MIDI: midi, Duration: ms * time.Millisecond}
	}
	for _, c := range []struct {
		name  string
		in    []piezotone.Note
		o     FitOptions
		want  string
		warns []string
	}{
		{"two equal notes get a 5 ms gap", []piezotone.Note{n(79, 250), n(72, 250), n(74, 250), n(piezotone.Rest, 250), n(76, 500), n(76, 250)}, FitOptions{}, "G5:250 C5:250 D5:250 R:250 E5:495 R:5 E5:250", nil},
		{"a bass at C3 and G2 moves up three octaves", []piezotone.Note{n(48, 500), n(43, 500)}, FitOptions{}, "C6:500 G5:500", []string{"moved the melody up by 3 octave(s) into 403 to 11840 Hz"}},
		{"a negative length that wraps to a positive int on a 32-bit build drops the note", []piezotone.Note{n(81, 1000), n(83, -(1<<31 + 1000))}, noLimits, "A5:1000", []string{"dropped 1 note(s) shorter than 5 ms"}},
	} {
		if got, warns := Fit(c.in, c.o); Melody(got) != c.want || !slices.Equal(warns, c.warns) {
			t.Errorf("%s: Fit = %q, %q; want %q, %q", c.name, Melody(got), warns, c.want, c.warns)
		}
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
		warns []string
	}{
		{"trim rests at the ends", []Step{r(300), n(120, 200), r(100)}, FitOptions{}, []Step{n(120, 200)}, nil},
		{"a short low note folds and does not move the melody", []Step{n(112, 400), n(114, 400), n(116, 400), n(68, 100)}, FitOptions{}, []Step{n(136, 400), n(138, 400), n(140, 395), r(5), n(140, 100)}, []string{"moved the melody up by 1 octave(s) into 403 to 11840 Hz", "moved 1 note(s) by octaves into 403 to 11840 Hz"}},
		{"boundaries 12, 13, 31 round to 10, 15, 30", []Step{n(120, 12), n(122, 1), n(124, 18)}, FitOptions{}, []Step{n(120, 10), n(122, 5), n(124, 15)}, nil},
		{"drop a note shorter than the grid", []Step{n(120, 11), n(122, 1), n(124, 18)}, FitOptions{}, []Step{n(120, 10), n(124, 20)}, []string{"dropped 1 note(s) shorter than 5 ms"}},
		{"merge rests", []Step{n(120, 100), r(50), r(50), n(122, 100)}, FitOptions{}, []Step{n(120, 100), r(100), n(122, 100)}, nil},
		{"split a long note", []Step{n(120, 3000)}, FitOptions{}, []Step{n(120, 1275), n(120, 1275), n(120, 450)}, nil},
		{"cut at max notes", []Step{n(120, 100), r(100), n(122, 100), n(124, 100)}, FitOptions{MaxNotes: 2}, []Step{n(120, 100)}, []string{"dropped the last 0.2 s (2 note(s)): one play holds at most 2 note(s) and 30 s"}},
		{"a max time between two 5 ms steps goes down to the grid", []Step{n(120, 1000)}, FitOptions{MaxMS: 7}, []Step{n(120, 5)}, []string{"dropped the last 1.0 s (0 note(s)): one play holds at most 104 note(s) and 0 s"}},
		{"cut exactly at max time gives no 0 ms step", []Step{n(120, 100), n(122, 100), n(124, 100)}, FitOptions{MaxMS: 200}, []Step{n(120, 100), n(122, 100)}, []string{"dropped the last 0.1 s (1 note(s)): one play holds at most 104 note(s) and 0 s"}},
		{"a 5 ms note before the same note gets no gap", []Step{n(120, 5), n(120, 100)}, FitOptions{}, []Step{n(120, 5), n(120, 100)}, nil},
		{"one octave below the range moves up by one", []Step{n(MinIndex-24, 100)}, FitOptions{}, []Step{n(MinIndex, 100)}, []string{"moved the melody up by 1 octave(s) into 403 to 11840 Hz"}},
		{"one octave above the range moves down by one", []Step{n(MaxIndex+24, 100)}, FitOptions{}, []Step{n(MaxIndex, 100)}, []string{"moved the melody down by 1 octave(s) into 403 to 11840 Hz"}},
		{"a cut counts each dropped piece of a long note", []Step{n(120, 1000), n(122, 3000)}, FitOptions{MaxMS: 1500}, []Step{n(120, 1000), n(122, 500)}, []string{"dropped the last 2.5 s (2 note(s)): one play holds at most 104 note(s) and 1 s"}},
		{"a cut counts the rest of a note and each later note", []Step{n(120, 2*MaxNoteMS), n(121, MaxNoteMS)}, FitOptions{MaxNotes: 1}, []Step{n(120, MaxNoteMS)}, []string{"dropped the last 2.5 s (2 note(s)): one play holds at most 1 note(s) and 30 s"}},
		{"only rests give no steps", []Step{r(100), r(100)}, FitOptions{}, nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, warns := fit(tc.in, tc.o)
			if !slices.Equal(got, tc.want) || !slices.Equal(warns, tc.warns) {
				t.Errorf("fit = %v, %q; want %v, %q", got, warns, tc.want, tc.warns)
			}
			checkPlayable(t, got)
		})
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

func TestWarningsGiveTheFrequenciesOfTheIndexRange(t *testing.T) {
	hz := func(index int) float64 { return 13.75 * math.Pow(2, float64(index)/24) }
	want := fmt.Sprintf("%.0f to %.0f Hz", hz(MinIndex), hz(MaxIndex))
	if rangeHz != want {
		t.Errorf("rangeHz = %q, want %q, the frequencies of MinIndex and MaxIndex", rangeHz, want)
	}
}

func TestFitKeepsTheLengthOfNotesThatAreNotWholeMilliseconds(t *testing.T) {
	var notes []piezotone.Note
	const triplet, count = time.Second / 6, 600
	for i := range count {
		notes = append(notes, piezotone.Note{MIDI: 69 + i%2, Duration: triplet})
	}
	steps, _ := Fit(notes, noLimits)
	total := 0
	for _, s := range steps {
		total += s.MS
	}
	if want := int((count * triplet).Milliseconds()); total < want-UnitMS || total > want+UnitMS {
		t.Errorf("%d notes of 1/6 s give %d ms; want %d ms within one step: the parts below 1 ms add up", count, total, want)
	}
}

func TestFitCutsTheMelodyAtMaxMelody(t *testing.T) {
	got, warns := Fit([]piezotone.Note{{MIDI: 69, Duration: piezotone.MaxMelody + time.Hour}}, noLimits)
	want, wantWarns := Fit([]piezotone.Note{{MIDI: 69, Duration: piezotone.MaxMelody}}, noLimits)
	if !slices.Equal(got, want) || len(warns) != len(wantWarns)+1 || !strings.Contains(warns[len(warns)-1], "24 h") {
		t.Errorf("a 25 h note gave %d steps and warnings %q; want the %d steps of a 24 h note and a warning about 24 h", len(got), warns, len(want))
	}
}

func TestSplitAndCutStopsAtTheCut(t *testing.T) {
	var steps []Step
	var warns []string
	done := make(chan struct{})
	go func() {
		steps, warns = splitAndCut([]Step{{Index: 120, MS: math.MaxInt}}, FitOptions{MaxNotes: 1, MaxMS: math.MaxInt})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("splitAndCut still runs after 10 s: it splits the part past the cut piece by piece")
	}
	wantDropped := fmt.Sprintf("(%d note(s))", (math.MaxInt-MaxNoteMS-1)/MaxNoteMS+1)
	if len(steps) != 1 || steps[0].MS != MaxNoteMS || len(warns) != 1 || !strings.Contains(warns[0], wantDropped) {
		t.Errorf("got %v and %q; want one %d ms step and a warning with %s", steps, warns, MaxNoteMS, wantDropped)
	}
}

// TestFitMatchesTheLeanModel replays testdata/lean-fit.jsonl, which
// `lean --run docs/lean/Piezotone.lean` writes from the Lean model of Fit
// (docs/adr/0007). An octave vector checks the shift, the fold count and
// the index of each pitched note; a 5 ms rest between the notes keeps them
// apart. A grid vector checks the length of each note on the 5 ms grid. A
// split vector checks the pieces of one long note.
func TestFitMatchesTheLeanModel(t *testing.T) {
	vectors, err := os.ReadFile("testdata/lean-fit.jsonl")
	if n := bytes.Count(vectors, []byte("\n")); err != nil || n < 1131 {
		t.Fatalf("%d vectors, %v; want the full grid: run lean --run docs/lean/Piezotone.lean", n, err)
	}
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	for line := range bytes.Lines(vectors) {
		var v struct {
			Kind          string
			MIDI, MS      []int
			Shift, Folded int
			Index, Grid   []int
			Note          int
			Pieces        []int
		}
		if err := json.Unmarshal(line, &v); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		var notes []piezotone.Note
		var want []Step
		var wantWarns []string
		switch {
		case v.Shift > 0:
			wantWarns = append(wantWarns, fmt.Sprintf("moved the melody up by %d octave(s) into 403 to 11840 Hz", v.Shift))
		case v.Shift < 0:
			wantWarns = append(wantWarns, fmt.Sprintf("moved the melody down by %d octave(s) into 403 to 11840 Hz", -v.Shift))
		}
		if v.Folded > 0 {
			wantWarns = append(wantWarns, fmt.Sprintf("moved %d note(s) by octaves into 403 to 11840 Hz", v.Folded))
		}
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

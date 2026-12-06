package rtttl

import (
	"strings"
	"testing"
	"time"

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

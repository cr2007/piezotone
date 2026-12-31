package rtttl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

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
		{"a tempo below the slowest tempo goes up to 25", []note{{69, 1000}}, Options{BPM: 24}, "piezotone:d=16,o=4,b=25:a.", []string{"set the tempo to 25 BPM: 24 is slower than the slowest tempo"}},
		{"the slowest tempo stays", []note{{69, 1000}}, Options{BPM: 25}, "piezotone:d=16,o=4,b=25:a.", nil},
		{"a tempo above the fastest tempo goes down to 900", []note{{69, 1000}}, Options{BPM: 10000}, "piezotone:d=1,o=4,b=900:a.,a.,2a.", []string{"set the tempo to 900 BPM: 10000 is faster than the fastest tempo"}},
		{"the fastest tempo stays", []note{{69, 1000}}, Options{BPM: 900}, "piezotone:d=1,o=4,b=900:a.,a.,2a.", nil},
		{"rests do not count for the octave in the header", []note{{piezotone.Rest, 1000}, {69, 1000}, {piezotone.Rest, 1000}}, Options{BPM: 60}, "piezotone:d=4,o=4,b=60:p,a,p", nil},
		{"the 10-byte limit cuts before the second ü, not in it", nil, Options{Name: "Ölçüğüm"}, "Ölçüğ:d=4,o=6,b=25:", []string{"cut the name to \"Ölçüğ\": the limit is 10 bytes"}},
		{"no letter starts in the first 10 bytes of the name", nil, Options{Name: strings.Repeat("\x80", 12)}, ":d=4,o=6,b=25:", []string{"cut the name to \"\": the limit is 10 bytes"}},
		{"a control character in a file name does not reach the terminal", nil, Options{Name: "a\x1b[8m\nb\u0085"}, "a[8mb:d=4,o=6,b=25:", nil},
		{"a C1 control that two bytes form after a removed colon goes too", nil, Options{Name: "x\xc2:\x85y"}, "xy:d=4,o=6,b=25:", nil},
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
		var wantWarns []string
		if v.Shift != 0 {
			wantWarns = append(wantWarns, fmt.Sprintf("moved the melody by %+d octave(s) into octaves 4 to 7", v.Shift))
		}
		if v.Folded > 0 {
			wantWarns = append(wantWarns, fmt.Sprintf("moved %d note(s) by octaves into octaves 4 to 7", v.Folded))
		}
		got, warns := Encode(notes, Options{Name: "lean", BPM: 125})
		if keys := rtttlKeys(t, got); !slices.Equal(keys, v.Key) || !slices.Equal(warns, wantWarns) {
			t.Errorf("vector %+v: Encode gave %q (keys %v) and %q; the Lean model gives keys %v and %q", v, got, keys, warns, v.Key, wantWarns)
		}
	}
}

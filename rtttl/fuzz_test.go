package rtttl

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/cr2007/piezotone"
)

// fuzzNotes turns each 3 bytes of b into a note: the first byte modulo 129
// is the key (128 is a rest), the next 2 bytes are the duration in ms.
func fuzzNotes(b []byte) []piezotone.Note {
	const restByte, bytesPerNote = 128, 3
	var out []piezotone.Note
	var t time.Duration
	for ; len(b) >= bytesPerNote; b = b[bytesPerNote:] {
		m := int(b[0] % (restByte + 1))
		if m == restByte {
			m = piezotone.Rest
		}
		msBigEndian := int(b[1])<<8 | int(b[2])
		d := time.Duration(msBigEndian) * time.Millisecond
		out = append(out, piezotone.Note{MIDI: m, Start: t, Duration: d})
		t += d
	}
	return out
}

func FuzzEncode(f *testing.F) {
	f.Add([]byte{69, 0, 200, 128, 0, 50, 0, 1, 0}, 0, "")
	f.Add([]byte{127, 255, 255}, 25, "a\x1b[8m\nb")
	f.Add([]byte{}, 0, "x\xc2:\x85y")
	f.Fuzz(func(t *testing.T, b []byte, bpm int, name string) {
		notes := fuzzNotes(b)
		checkMoveIntoRangeMatchesTheOldCode(t, 0, notes)
		tune, _ := Encode(notes, Options{Name: name, BPM: bpm % 1000})
		head := strings.Split(tune, ":")
		if len(head) != 3 || len(head[0]) > 10 {
			t.Fatalf("bad sections in %q", tune)
		}
		if strings.ContainsFunc(head[0], unicode.IsControl) {
			t.Fatalf("name %q gives a control character in %q", name, head[0])
		}
		for _, tok := range strings.Split(head[2], ",") {
			if tok == "" && len(notes) == 0 {
				continue
			}
			tok = strings.TrimSuffix(tok, ".")
			i := strings.IndexAny(tok, "abcdefgp")
			if i < 0 {
				t.Fatalf("token %q in %q has no note", tok, tune)
			}
			if d := tok[:i]; d != "" && !slices.Contains([]string{"1", "2", "4", "8", "16", "32"}, d) {
				t.Fatalf("token %q in %q has a bad length", tok, tune)
			}
			name := strings.TrimLeft(tok[i:], "abcdefgp#")
			if o, err := strconv.Atoi(name); name != "" && (err != nil || o < MinOctave || o > MaxOctave) {
				t.Fatalf("token %q in %q has a bad octave", tok, tune)
			}
		}
	})
}

package rtttl

import (
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/cr2007/piezotone"
)

// FuzzEncode reads each 3 bytes of b as a note: the MIDI key plus 1 modulo
// 129 (0 is a rest), then the length in ms in 2 bytes.
func FuzzEncode(f *testing.F) {
	f.Add([]byte{70, 0, 200, 0, 0, 50, 1, 1, 0}, 0, "")
	f.Add([]byte{128, 255, 255}, 25, "a\x1b[8m\nb")
	f.Add([]byte{}, 0, "x\xc2:\x85y")
	f.Fuzz(func(t *testing.T, b []byte, bpm int, name string) {
		var notes []piezotone.Note
		for ; len(b) >= 3; b = b[3:] {
			ms := int(b[1])<<8 | int(b[2])
			notes = append(notes, piezotone.Note{MIDI: int(b[0]%129) - 1, Duration: time.Duration(ms) * time.Millisecond})
		}
		checkMoveIntoRangeMatchesTheOldCode(t, notes)
		tune, _ := Encode(notes, Options{Name: name, BPM: bpm % 1000})
		if head, _, _ := strings.Cut(tune, ":"); len(head) > 10 || strings.ContainsFunc(head, unicode.IsControl) {
			t.Fatalf("name %q gives %q; want at most 10 bytes and no control character", name, head)
		}
		if keys := rtttlKeys(t, tune); len(keys) == 0 && len(notes) > 0 {
			t.Fatalf("%d notes give no token in %q", len(notes), tune)
		}
	})
}

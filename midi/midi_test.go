package midi

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cr2007/piezotone"
)

func TestWriteRefusesOnlyADeltaPastTheSMFLimit(t *testing.T) {
	const maxDelta = 0x0FFFFFFF * time.Millisecond
	ms := time.Millisecond
	for _, c := range []struct {
		name    string
		notes   []piezotone.Note
		wantErr string
	}{
		{"note one ms past the 4-byte VLQ", []piezotone.Note{{MIDI: 60, Duration: maxDelta + ms}}, "midi: note 0:"},
		{"note past 2^32 ms", []piezotone.Note{{MIDI: 60, Duration: (1<<32 + 5) * ms}}, "midi: note 0:"},
		{"rests that add up past the limit", []piezotone.Note{{MIDI: piezotone.Rest, Duration: maxDelta}, {MIDI: piezotone.Rest, Duration: ms}, {MIDI: 60, Duration: ms}}, "midi: note 1:"},
		{"last rest past the limit", []piezotone.Note{{MIDI: 60, Duration: ms}, {MIDI: piezotone.Rest, Duration: maxDelta + ms}}, "midi: note 1:"},
		{"MIDI 128 is a rest", []piezotone.Note{{MIDI: 128, Duration: maxDelta}, {MIDI: piezotone.Rest, Duration: ms}}, "midi: note 1:"},
		{"negative duration", []piezotone.Note{{MIDI: 60, Duration: -ms}}, "midi: note 0:"},
		{"a rest and a note of exactly the limit", []piezotone.Note{{MIDI: piezotone.Rest, Duration: maxDelta}, {MIDI: 60, Duration: maxDelta}}, "<nil>"},
		{"a note shorter than the rest before it", []piezotone.Note{{MIDI: piezotone.Rest, Duration: 500 * ms}, {MIDI: 60, Start: 500 * ms, Duration: 10 * ms}}, "<nil>"},
		{"a note shorter than 1 ms is a valid delta of 0 ms", []piezotone.Note{{MIDI: 60, Duration: 500 * time.Microsecond}}, "<nil>"},
	} {
		var b bytes.Buffer
		err := Write(&b, c.notes)
		wroteBytes, wantBytes := b.Len() > 0, err == nil
		if !strings.HasPrefix(fmt.Sprint(err), c.wantErr) || wroteBytes != wantBytes {
			t.Errorf("%s: wrote %d bytes, error %v; want the error %s, and bytes only when there is no error", c.name, b.Len(), err, c.wantErr)
		}
	}
}

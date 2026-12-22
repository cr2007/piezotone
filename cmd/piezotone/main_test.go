package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cr2007/piezotone"
	"gitlab.com/gomidi/midi/v2"
	"gitlab.com/gomidi/midi/v2/smf"
)

func songFile(t *testing.T) string {
	t.Helper()
	return midiFile(t, []uint8{45, 47, 49}, 240)
}

func midiFile(t *testing.T, keys []uint8, ticks uint32) string {
	t.Helper()
	var tr smf.Track
	for _, k := range keys {
		tr.Add(0, midi.NoteOn(0, k, 100))
		tr.Add(ticks, midi.NoteOff(0, k))
	}
	tr.Close(0)
	s := smf.New()
	s.TimeFormat = smf.MetricTicks(480)
	s.Add(tr)
	file := filepath.Join(t.TempDir(), "song.mid")
	var b bytes.Buffer
	if _, err := s.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestRunOpenDisplayMovesLowNotesUpTwoOctaves(t *testing.T) {
	file := songFile(t)
	var out, errOut bytes.Buffer
	if err := run([]string{"-max-notes", "2", file}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	m := strings.TrimSpace(out.String())
	if want := "A4:250 B4:250"; m != want {
		t.Errorf("stdout %q, want %q", m, want)
	}
	if !strings.Contains(errOut.String(), "moved the melody up by 2 octave") || !strings.Contains(errOut.String(), "(1 note(s))") {
		t.Errorf("stderr %q", errOut.String())
	}
}

func TestRunMIDIFormatWritesNotesThatReadBack(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out.mid")
	if err := run([]string{"-format", "midi", "-o", out, songFile(t)}, new(bytes.Buffer), new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	notes, err := piezotone.FromMIDI(f, piezotone.MIDIOptions{Track: -1, Channel: -1})
	if err != nil || len(notes) != 3 || notes[0].MIDI != 45 || notes[2].Duration.Milliseconds() != 250 {
		t.Errorf("read back %v, %v", notes, err)
	}
}

func TestRunRefusesBadArgumentsAndFiles(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "x.txt")
	os.WriteFile(bad, []byte("not audio"), 0o600)
	for _, args := range [][]string{{}, {"a", "b"}, {bad}, {"/no/such/file"}, {"-format", "wav", bad}} {
		if err := run(args, new(bytes.Buffer), new(bytes.Buffer)); err == nil {
			t.Errorf("run(%q): no error", args)
		}
	}
}

func TestRunNoCutByDefault(t *testing.T) {
	var keys []uint8
	for i := range 130 {
		keys = append(keys, uint8(60+i%12))
	}
	file := midiFile(t, keys, 480)
	var out bytes.Buffer
	if err := run([]string{file}, &out, new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Fields(out.String())); n != 130 {
		t.Errorf("%d steps, want all 130: opendisplay buzz plays several frames", n)
	}
}

func TestCLIExitCodesAndMessages(t *testing.T) {
	short := midiFile(t, []uint8{69}, 1)
	for _, c := range []struct {
		name   string
		args   []string
		code   int
		stderr string
	}{
		{"help is not an error", []string{"-h"}, 0, "Usage:"},
		{"a bad flag prints its error once", []string{"-nosuch", "x"}, 2, "flag provided but not defined: -nosuch\n"},
		{"warnings print when the buzzer can play no note", []string{short}, 2, "dropped 1 note(s) shorter than 5 ms"},
	} {
		var errOut bytes.Buffer
		code := cli(c.args, new(bytes.Buffer), &errOut)
		if code != c.code || !strings.Contains(errOut.String(), c.stderr) || strings.Count(errOut.String(), "not defined") > 1 {
			t.Errorf("%s: exit %d, stderr %q; want exit %d and %q once", c.name, code, errOut.String(), c.code, c.stderr)
		}
	}
}

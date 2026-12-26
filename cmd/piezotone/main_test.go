package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cr2007/piezotone"
	"gitlab.com/gomidi/midi/v2"
	"gitlab.com/gomidi/midi/v2/smf"
)

// songFile returns the path of a MIDI file that plays A2, B2 and C#3 for
// 250 ms each.
func songFile(t *testing.T) string {
	t.Helper()
	return midiFile(t, []uint8{45, 47, 49}, 240)
}

// midiFile returns the path of a new MIDI file that plays keys one after the
// other, each for ticks at 480 ticks per quarter note and 120 BPM.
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
	if err := os.WriteFile(bad, []byte("not audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		rule string
		args []string
		want string
	}{
		{"no FILE", nil, "give one FILE"},
		{"two FILEs", []string{"a", "b"}, "give one FILE"},
		{"a file that is not MIDI or audio", []string{bad}, "unknown file format"},
		{"a missing file", []string{"/no/such/file"}, "/no/such/file"},
		{"an unknown -format", []string{"-format", "wav", bad}, "unknown format"},
		{"a device, refused before the read so that /dev/zero cannot fill the memory", []string{os.DevNull}, "not a regular file"},
	} {
		if err := run(c.args, new(bytes.Buffer), new(bytes.Buffer)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: run(%q) gave %v, want an error with %q", c.rule, c.args, err, c.want)
		}
	}
}

func TestRunInputLimitFitsInASlice(t *testing.T) {
	if n := int(maxInputBytes); int64(n) != maxInputBytes {
		t.Errorf("maxInputBytes = %d does not fit in an int: a file of that size makes make panic on a 32-bit build", maxInputBytes)
	}
}

func TestRunRefusalsQuoteTheFileName(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a\x1b[2Jb")
	if err := os.Mkdir(name, 0o700); err != nil {
		t.Skipf("this system has no such file name: %v", err)
	}
	err := run([]string{name}, new(bytes.Buffer), new(bytes.Buffer))
	if err == nil || strings.Contains(err.Error(), "\x1b") {
		t.Errorf("run gave %q; want an error with no control character of the file name", err)
	}
}

func TestRunRefusesAFileLargerThanTheInputLimit(t *testing.T) {
	file := songFile(t)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	defaultLimit := maxInputBytes
	t.Cleanup(func() { maxInputBytes = defaultLimit })
	maxInputBytes = info.Size()
	if err := run([]string{file}, new(bytes.Buffer), new(bytes.Buffer)); err != nil {
		t.Errorf("a file of exactly the limit gave %v", err)
	}
	maxInputBytes = info.Size() - 1
	if err := run([]string{file}, new(bytes.Buffer), new(bytes.Buffer)); err == nil || !strings.Contains(err.Error(), "input limit") {
		t.Errorf("a file 1 byte past the limit gave %v; want an input limit error", err)
	}
}

func TestCLIRefusesToOverwriteTheInput(t *testing.T) {
	file := songFile(t)
	link := filepath.Join(t.TempDir(), "link.mid")
	if err := os.Link(file, link); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{file, link} {
		if code := cli([]string{"-o", out, file}, new(bytes.Buffer), new(bytes.Buffer)); code == 0 {
			t.Errorf("-o %s: exit 0, want an error: it names the input file", out)
		}
		if after, _ := os.ReadFile(file); !bytes.Equal(after, before) {
			t.Fatalf("-o %s: the input changed from %d to %d bytes", out, len(before), len(after))
		}
	}
}

func TestCLIWritesOverAnotherExistingFile(t *testing.T) {
	in, out := songFile(t), songFile(t)
	var stderr bytes.Buffer
	if code := cli([]string{"-o", out, in}, new(bytes.Buffer), &stderr); code != 0 {
		t.Errorf("-o to another existing file: exit %d, %q; want exit 0", code, stderr.String())
	}
	missing := filepath.Join(t.TempDir(), "missing.mid")
	if err := run([]string{"-o", out, missing}, new(bytes.Buffer), new(bytes.Buffer)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing input with an existing -o file gave %v; want a file-not-found error, not a same-file error", err)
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
		{"a negative -max-notes is an error, not a cut at 104 notes", []string{"-max-notes", "-1", songFile(t)}, 2, "-max-notes -1"},
	} {
		var errOut bytes.Buffer
		code := cli(c.args, new(bytes.Buffer), &errOut)
		if code != c.code || !strings.Contains(errOut.String(), c.stderr) || strings.Count(errOut.String(), "not defined") > 1 {
			t.Errorf("%s: exit %d, stderr %q; want exit %d and %q once", c.name, code, errOut.String(), c.code, c.stderr)
		}
	}
}

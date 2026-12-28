package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
		{"-voicing 0, which the library reads as its default", []string{"-voicing", "0", bad}, "-voicing 0"},
		{"-voicing NaN", []string{"-voicing", "NaN", bad}, "-voicing NaN"},
		{"-min-note 0, which the library reads as its default", []string{"-min-note", "0", bad}, "-min-note 0"},
		{"a negative -min-note", []string{"-min-note", "-5", bad}, "-min-note -5"},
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
	silent := filepath.Join(t.TempDir(), "silent.wav")
	if err := os.WriteFile(silent, pcm16WAV(8000, 8000), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		args   []string
		code   int
		stderr string
	}{
		{"help is not an error", []string{"-h"}, 0, "Usage:"},
		{"a bad flag prints its error once", []string{"-nosuch", "x"}, 2, "flag provided but not defined: -nosuch\n"},
		{"warnings print when the buzzer can play no note", []string{short}, 2, "dropped 1 note(s) shorter than 5 ms"},
		{"a silent file gives no advice about -voicing", []string{silent}, 2, "-Inf dBFS, 0% voiced frames, best pitch contrast 0.0 (voicing 3.0)\nThe audio is silent.\n"},
		{"a missing file is quoted", []string{"no\x1b[2Jfile"}, 2, `"no\x1b[2Jfile": `},
		{"an output path that does not open is quoted", []string{"-o", filepath.Join("nodir", "a\x1b[2Jb"), songFile(t)}, 2, "a\\x1b[2Jb\": "},
		{"a negative -max-notes is an error, not a cut at 104 notes", []string{"-max-notes", "-1", songFile(t)}, 2, "-max-notes -1"},
	} {
		var errOut bytes.Buffer
		code := cli(c.args, new(bytes.Buffer), &errOut)
		if code != c.code || !strings.Contains(errOut.String(), c.stderr) || strings.Count(errOut.String(), "not defined") > 1 {
			t.Errorf("%s: exit %d, stderr %q; want exit %d and %q once", c.name, code, errOut.String(), c.code, c.stderr)
		}
	}
}

// cliModelState is one state of docs/tla/CLI.tla.
type cliModelState struct {
	stage, format, err, output string
	stderr                     []string
	exit                       int
}

// cliModelStep is one step of docs/tla/CLI.tla: its action and the state after it.
type cliModelStep struct {
	action string
	to     *cliModelState
}

// readCLIModel returns the initial state and the steps out of each state
// of testdata/CLI.dot, the state graph that TLC dumps for docs/tla/CLI.tla.
func readCLIModel(t *testing.T) (*cliModelState, map[*cliModelState][]cliModelStep) {
	t.Helper()
	b, err := os.ReadFile("testdata/CLI.dot")
	if err != nil {
		t.Fatal(err)
	}
	nodeLine := regexp.MustCompile(`^(-?\d+) \[label="((?:[^"\\]|\\.)*)"`)
	edgeLine := regexp.MustCompile(`^(-?\d+) -> (-?\d+) \[label="(\w+)"`)
	states := map[string]*cliModelState{}
	var init *cliModelState
	for line := range strings.Lines(string(b)) {
		if m := nodeLine.FindStringSubmatch(line); m != nil {
			s, err := parseCLIModelState(m[2])
			if err != nil {
				t.Fatalf("state %s: %v", m[1], err)
			}
			states[m[1]] = s
			if s.stage == "parse" {
				init = s
			}
		}
	}
	steps := map[*cliModelState][]cliModelStep{}
	for line := range strings.Lines(string(b)) {
		if m := edgeLine.FindStringSubmatch(line); m != nil && m[1] != m[2] {
			from, to := states[m[1]], states[m[2]]
			if from == nil || to == nil {
				t.Fatalf("step %q names a state that the graph does not list", line)
			}
			steps[from] = append(steps[from], cliModelStep{m[3], to})
		}
	}
	if init == nil || len(steps) == 0 {
		t.Fatalf("testdata/CLI.dot has no initial state or no step")
	}
	return init, steps
}

// parseCLIModelState returns the state in the TLC node label: lines
// "/\ name = value" in DOT escapes.
func parseCLIModelState(label string) (*cliModelState, error) {
	text, err := strconv.Unquote(`"` + label + `"`)
	if err != nil {
		return nil, err
	}
	s := &cliModelState{}
	strs := map[string]*string{"stage": &s.stage, "format": &s.format, "err": &s.err, "output": &s.output}
	for line := range strings.Lines(text) {
		name, value, ok := strings.Cut(strings.TrimSpace(strings.TrimPrefix(line, `/\ `)), " = ")
		switch {
		case !ok:
			return nil, fmt.Errorf("line %q is not name = value", line)
		case strs[name] != nil:
			*strs[name], err = strconv.Unquote(value)
		case name == "exit":
			s.exit, err = strconv.Atoi(value)
		case name == "stderr":
			for _, kind := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(value, "<<"), ">>"), ", ") {
				if kind == "" {
					continue
				}
				k, err := strconv.Unquote(kind)
				if err != nil {
					return nil, fmt.Errorf("stderr %s: %w", value, err)
				}
				s.stderr = append(s.stderr, k)
			}
		default:
			return nil, fmt.Errorf("unknown variable %q", name)
		}
		if err != nil {
			return nil, fmt.Errorf("%s = %s: %w", name, value, err)
		}
	}
	return s, nil
}

// cliModelPaths returns every path of steps from s to a state with stage
// "done".
func cliModelPaths(s *cliModelState, steps map[*cliModelState][]cliModelStep) [][]cliModelStep {
	if s.stage == "done" {
		return [][]cliModelStep{nil}
	}
	var paths [][]cliModelStep
	for _, st := range steps[s] {
		for _, rest := range cliModelPaths(st.to, steps) {
			paths = append(paths, append([]cliModelStep{st}, rest...))
		}
	}
	return paths
}

// cliRun is a CLI call that a path of the model drives.
type cliRun struct {
	flags                          []string
	input                          []byte
	noFile, sameFile, missingInput bool
	dirInput, tooLarge, writeFails bool
}

// cliStepKey returns the name of the outcome of the step from s: the
// action, then the format, the error or "ok", then "+warn" when it prints
// a warning and "+partial" when it cuts the output.
func cliStepKey(s *cliModelState, st cliModelStep) string {
	key := st.action + ":ok"
	switch {
	case st.to.stage == "cli":
		key = st.action + ":" + st.to.err
	case st.action == "Parse":
		key = st.action + ":" + st.to.format
	}
	if len(st.to.stderr) > len(s.stderr) && st.to.stderr[len(st.to.stderr)-1] == "warn" {
		key += "+warn"
	}
	if st.action == "Write" && st.to.output == "partial" {
		key += "+partial"
	}
	return key
}

// cliStderrKinds returns the kind of each part of the stderr text of the
// CLI, as docs/tla/CLI.tla names it: "usage" for the usage text, "flagMsg"
// for the error of the flag package, "line" for a warning or an error and
// "hint" for the hint.
func cliStderrKinds(stderr, usage string) []string {
	var kinds []string
	for i, part := range strings.Split(stderr, usage) {
		if i > 0 {
			kinds = append(kinds, "usage")
		}
		for line := range strings.Lines(part) {
			kind := "hint"
			switch {
			case strings.HasPrefix(line, "flag provided but not defined: "):
				kind = "flagMsg"
			case strings.HasPrefix(line, "piezotone: "):
				kind = "line"
			case len(kinds) > 0 && kinds[len(kinds)-1] == "hint":
				continue
			}
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

// pcm16WAV returns a mono 16-bit PCM WAV file of n silent samples at rate.
func pcm16WAV(rate, n int) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00")
	b = binary.LittleEndian.AppendUint32(b, uint32(rate))
	b = binary.LittleEndian.AppendUint32(b, uint32(2*rate))
	b = append(b, "\x02\x00\x10\x00data"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(2*n))
	b = append(b, make([]byte, 2*n)...)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	return b
}

// TestCLIFollowsEveryPathOfTheModel replays every path of the TLA+ model of
// the CLI (docs/tla/CLI.tla, docs/adr/0007) from the state graph that TLC
// dumps. Each step of a path sets a part of one CLI call. The test checks
// the end state of the model: the exit code, the output file and the kinds
// of the stderr lines. It runs each path with an old -o file.
func TestCLIFollowsEveryPathOfTheModel(t *testing.T) {
	read := func(b []byte) func(*cliRun) { return func(r *cliRun) { r.input = b } }
	a4, errA4 := os.ReadFile(midiFile(t, []uint8{69}, 480))
	a2, errA2 := os.ReadFile(midiFile(t, []uint8{45}, 480))
	tooShort, errShort := os.ReadFile(midiFile(t, []uint8{69}, 1))
	if err := errors.Join(errA4, errA2, errShort); err != nil {
		t.Fatal(err)
	}
	drivers := map[string]func(*cliRun){
		"Parse:opendisplay":   func(r *cliRun) { r.flags = append(r.flags, "-format", "opendisplay") },
		"Parse:rtttl":         func(r *cliRun) { r.flags = append(r.flags, "-format", "rtttl") },
		"Parse:midi":          func(r *cliRun) { r.flags = append(r.flags, "-format", "midi") },
		"Parse:other":         func(r *cliRun) { r.flags = append(r.flags, "-format", "wav") },
		"Parse:help":          func(r *cliRun) { r.flags = append(r.flags, "-h") },
		"Parse:flag":          func(r *cliRun) { r.flags = append(r.flags, "-nosuch") },
		"Args:ok":             func(*cliRun) {},
		"Args:args":           func(r *cliRun) { r.noFile = true },
		"Args:maxNotes":       func(r *cliRun) { r.flags = append(r.flags, "-max-notes", "-1") },
		"Format:ok":           func(*cliRun) {},
		"Format:format":       func(*cliRun) {},
		"Format:sameFile":     func(r *cliRun) { r.sameFile = true },
		"Read:ok":             func(*cliRun) {},
		"Read:read":           func(r *cliRun) { r.missingInput = true },
		"Read:notRegular":     func(r *cliRun) { r.dirInput = true },
		"Read:tooLarge":       func(r *cliRun) { r.tooLarge = true },
		"Convert:ok":          func(*cliRun) {},
		"Convert:fromMIDI":    read([]byte("MThd\x00\x00\x00\x06\x00")),
		"Convert:decode":      read([]byte("not audio")),
		"Convert:noNotes":     read(pcm16WAV(8000, 800)),
		"Convert:fromPCM":     read(pcm16WAV(50, 10)),
		"Encode:ok":           read(a4),
		"Encode:ok+warn":      read(a2),
		"Encode:noSteps+warn": read(tooShort),
		"Write:ok":            func(*cliRun) {},
		"Write:write":         func(r *cliRun) { r.writeFails = true },
		"Cli:ok":              func(*cliRun) {},
	}
	unreachable := map[string]string{
		"Encode:noSteps":      "Fit drops a pitched note only with a warning, and FromMIDI and FromPCM give a pitched note or an error",
		"Write:write+partial": "a write fails after some bytes only on a full disk or a like fault, which a test cannot make on each system",
		"Encode:midiWrite":    "midi.Write fails only past 74.5 h, and FromMIDI and FromPCM give at most 24 h",
	}
	defaultLimit := maxInputBytes
	t.Cleanup(func() { maxInputBytes = defaultLimit })
	var usage bytes.Buffer
	cli([]string{"-h"}, new(bytes.Buffer), &usage)
	init, steps := readCLIModel(t)
	used := map[string]bool{}
	paths := cliModelPaths(init, steps)
	for _, path := range paths {
		// Step 1: Map each step of the path to a part of the call.
		r := cliRun{input: a4}
		var keys []string
		skip := ""
		for i, st := range path {
			from := init
			if i > 0 {
				from = path[i-1].to
			}
			key := cliStepKey(from, st)
			keys, used[key] = append(keys, key), true
			if why, ok := unreachable[key]; ok {
				skip = why
			} else if drive := drivers[key]; drive != nil {
				drive(&r)
			} else {
				t.Fatalf("path %v: no driver for the step %s", keys, key)
			}
		}
		if skip != "" {
			continue
		}
		// Step 2: Make the files and run the CLI.
		dir := t.TempDir()
		in, out := filepath.Join(dir, "song.mid"), filepath.Join(dir, "out.txt")
		for name, b := range map[string][]byte{in: r.input, out: []byte("old\n")} {
			if err := os.WriteFile(name, b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		args := append([]string{"-o", out}, r.flags...)
		switch {
		case r.sameFile:
			args[1] = in
		case r.writeFails:
			args[1] = filepath.Join(dir, "missing", "out.txt")
		}
		switch {
		case r.noFile:
		case r.missingInput:
			args = append(args, filepath.Join(dir, "missing.mid"))
		case r.dirInput:
			args = append(args, dir)
		default:
			args = append(args, in)
		}
		maxInputBytes = defaultLimit
		if r.tooLarge {
			maxInputBytes = 1
		}
		var stdout, stderr bytes.Buffer
		code := cli(args, &stdout, &stderr)
		// Step 3: Compare the end state with the model.
		end := path[len(path)-1].to
		var wantKinds []string
		for _, k := range end.stderr {
			if k == "warn" || k == "error" {
				k = "line"
			}
			wantKinds = append(wantKinds, k)
		}
		got, _ := os.ReadFile(out)
		wroteOutput := string(got) != "old\n"
		gotInput, _ := os.ReadFile(in)
		if code != end.exit || wroteOutput != (end.output == "full") || len(got) == 0 || !bytes.Equal(gotInput, r.input) || stdout.Len() > 0 ||
			!slices.Equal(cliStderrKinds(stderr.String(), usage.String()), wantKinds) {
			t.Errorf("path %v, args %q: exit %d, output written %t, stdout %q, stderr %q; the model ends with %+v",
				keys, args, code, wroteOutput, stdout.String(), stderr.String(), *end)
		}
	}
	for key := range drivers {
		if !used[key] {
			t.Errorf("the driver of %s is for no step of the model", key)
		}
	}
	for key := range unreachable {
		if !used[key] {
			t.Errorf("the step %s marked unreachable is not in the model", key)
		}
	}
	t.Logf("%d paths, %d unreachable in Go", len(paths), len(unreachable))
}

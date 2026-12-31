package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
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

// tempFile returns the path of a new file name that holds b.
func tempFile(t *testing.T, name string, b []byte) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// songFile returns the path of a MIDI file that plays A2, B2 and C#3 for
// 250 ms each.
func songFile(t *testing.T) string {
	t.Helper()
	return tempFile(t, "song.mid", midiSong(t, 240, 45, 47, 49))
}

// midiSong returns a MIDI file that plays keys one after the other, each
// for ticks at 480 ticks per quarter note and 120 BPM.
func midiSong(t *testing.T, ticks uint32, keys ...uint8) []byte {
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
	var b bytes.Buffer
	if _, err := s.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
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
	if err := run([]string{"-format", "midi", "-o", out, songFile(t)}, io.Discard, io.Discard); err != nil {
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

func TestRunInputLimitFitsInASlice(t *testing.T) {
	if n := int(maxInputBytes); int64(n) != maxInputBytes {
		t.Errorf("maxInputBytes = %d does not fit in an int: a file of that size makes make panic on a 32-bit build", maxInputBytes)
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
	if err := run([]string{file}, io.Discard, io.Discard); err != nil {
		t.Errorf("a file of exactly the limit gave %v", err)
	}
	maxInputBytes = info.Size() - 1
	if err := run([]string{file}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "input limit") {
		t.Errorf("a file 1 byte past the limit gave %v; want an input limit error", err)
	}
}

func TestCLIRefusesToOverwriteTheInput(t *testing.T) {
	file := songFile(t)
	link := filepath.Join(t.TempDir(), "link.mid")
	before, readErr := os.ReadFile(file)
	if err := errors.Join(readErr, os.Link(file, link)); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{file, link} {
		if code := cli([]string{"-o", out, file}, io.Discard, io.Discard); code == 0 {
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
	if code := cli([]string{"-o", out, in}, io.Discard, &stderr); code != 0 {
		t.Errorf("-o to another existing file: exit %d, %q; want exit 0", code, stderr.String())
	}
	missing := filepath.Join(t.TempDir(), "missing.mid")
	if err := run([]string{"-o", out, missing}, io.Discard, io.Discard); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing input with an existing -o file gave %v; want a file-not-found error, not a same-file error", err)
	}
}

func TestRunNoCutByDefault(t *testing.T) {
	var keys []uint8
	for i := range 130 {
		keys = append(keys, uint8(60+i%12))
	}
	var out bytes.Buffer
	if err := run([]string{tempFile(t, "song.mid", midiSong(t, 480, keys...))}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Fields(out.String())); n != 130 {
		t.Errorf("%d steps, want all 130: opendisplay buzz plays several frames", n)
	}
}

func TestCLIExitCodesAndMessages(t *testing.T) {
	song, short := songFile(t), tempFile(t, "short.mid", midiSong(t, 1, 69))
	silent, text := tempFile(t, "silent.wav", pcm16WAV(8000, 8000)), tempFile(t, "x.txt", []byte("not audio"))
	dir, dirRefused := filepath.Join(t.TempDir(), "a\x1b[2Jb"), `a\x1b[2Jb" is not a regular file`
	if noSuchNameOnWindows := os.Mkdir(dir, 0o700) != nil; noSuchNameOnWindows {
		dirRefused = `a\x1b[2Jb": `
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
		{"an output path that does not open is quoted", []string{"-o", filepath.Join("nodir", "a\x1b[2Jb"), song}, 2, `a\x1b[2Jb": `},
		{"a directory is refused with its name quoted", []string{dir}, 2, dirRefused},
		{"a negative -max-notes is an error, not a cut at 104 notes", []string{"-max-notes", "-1", song}, 2, "-max-notes -1"},
		{"no FILE", nil, 2, "give one FILE"},
		{"two FILEs", []string{"a", "b"}, 2, "give one FILE"},
		{"a file that is not MIDI or audio", []string{text}, 2, "unknown file format"},
		{"a missing file", []string{"/no/such/file"}, 2, "/no/such/file"},
		{"an unknown -format", []string{"-format", "wav", text}, 2, "unknown format"},
		{"-voicing 0, which the library reads as its default", []string{"-voicing", "0", text}, 2, "-voicing 0"},
		{"-voicing NaN", []string{"-voicing", "NaN", text}, 2, "-voicing NaN"},
		{"-min-note 0, which the library reads as its default", []string{"-min-note", "0", text}, 2, "-min-note 0"},
		{"a negative -min-note", []string{"-min-note", "-5", text}, 2, "-min-note -5"},
		{"a device, refused before the read so that /dev/zero cannot fill the memory", []string{os.DevNull}, 2, "not a regular file"},
	} {
		var stderr bytes.Buffer
		code := cli(c.args, io.Discard, &stderr)
		got := stderr.String()
		if code != c.code || !strings.Contains(got, c.stderr) || strings.Count(got, "not defined") > 1 || strings.Contains(got, "\x1b") {
			t.Errorf("%s: exit %d, stderr %q; want exit %d and %q once", c.name, code, got, c.code, c.stderr)
		}
	}
}

// cliState is one state of docs/tla/CLI.tla, with the steps out of it.
type cliState struct {
	err, stderr, exit, format, output, stage string
	steps                                    []cliStep
}

// cliStep is one step of docs/tla/CLI.tla: the name of its outcome and the
// state after it.
type cliStep struct {
	key string
	to  *cliState
}

// readCLIModel returns the initial state of testdata/CLI.dot, the state
// graph that TLC dumps for docs/tla/CLI.tla.
func readCLIModel(t *testing.T) (init *cliState) {
	t.Helper()
	b, err := os.ReadFile("testdata/CLI.dot")
	if err != nil {
		t.Fatal(err)
	}
	graph := strings.NewReplacer(`\"`, "", `/\\ `, "", `\n`, " ").Replace(string(b))
	node := regexp.MustCompile(`(?m)^(-?\d+) \[label="err = (\w+) stderr = <<(.*?)>> exit = (-?\d+) format = (\w+) output = (\w+) stage = (\w+)"`)
	states := map[string]*cliState{}
	for _, m := range node.FindAllStringSubmatch(graph, -1) {
		states[m[1]] = &cliState{err: m[2], stderr: m[3], exit: m[4], format: m[5], output: m[6], stage: m[7]}
		if m[7] == "parse" {
			init = states[m[1]]
		}
	}
	edge := regexp.MustCompile(`(?m)^(-?\d+) -> (-?\d+) \[label="(\w+)"`)
	for _, m := range edge.FindAllStringSubmatch(graph, -1) {
		from, to := states[m[1]], states[m[2]]
		if from == nil || to == nil {
			t.Fatalf("step %q names a state that the graph does not list", m[0])
		}
		if from != to {
			from.steps = append(from.steps, cliStep{cliStepKey(m[3], from, to), to})
		}
	}
	if init == nil || len(init.steps) == 0 {
		t.Fatal("testdata/CLI.dot has no initial state or no step")
	}
	return init
}

// cliStepKey returns the name of the outcome of a step: the action, then
// the format, the error or "ok", then "+warn" when it prints a warning and
// "+partial" when it cuts the output.
func cliStepKey(action string, from, to *cliState) string {
	key := action + ":ok"
	switch {
	case to.stage == "cli":
		key = action + ":" + to.err
	case action == "Parse":
		key = action + ":" + to.format
	}
	if to.stderr != from.stderr && strings.HasSuffix(to.stderr, "warn") {
		key += "+warn"
	}
	if action == "Write" && to.output == "partial" {
		key += "+partial"
	}
	return key
}

// eachPath calls visit for each path of steps from s to a state with stage
// "done": with keys and the keys of its steps, and with its end state.
func (s *cliState) eachPath(keys []string, visit func(keys []string, end *cliState)) {
	if s.stage == "done" {
		visit(keys, s)
	}
	for _, st := range s.steps {
		st.to.eachPath(append(keys, st.key), visit)
	}
}

// cliCall is a CLI call that a path of the model drives. unreachable tells
// why no call can take the path.
type cliCall struct {
	flags, files     []string
	out, unreachable string
	input            []byte
	limit            int64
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
	init, a4 := readCLIModel(t), midiSong(t, 480, 69)
	t.Chdir(t.TempDir())
	noChange := func(*cliCall) {}
	flags := func(args ...string) func(*cliCall) {
		return func(c *cliCall) { c.flags = append(c.flags, args...) }
	}
	files := func(names ...string) func(*cliCall) { return func(c *cliCall) { c.files = names } }
	input := func(b []byte) func(*cliCall) { return func(c *cliCall) { c.input = b } }
	out := func(name string) func(*cliCall) { return func(c *cliCall) { c.out = name } }
	unreachable := func(why string) func(*cliCall) { return func(c *cliCall) { c.unreachable = why } }
	drivers := map[string]func(*cliCall){
		"Parse:opendisplay":   flags("-format", "opendisplay"),
		"Parse:rtttl":         flags("-format", "rtttl"),
		"Parse:midi":          flags("-format", "midi"),
		"Parse:other":         flags("-format", "wav"),
		"Parse:help":          flags("-h"),
		"Parse:flag":          flags("-nosuch"),
		"Args:ok":             noChange,
		"Args:args":           files(),
		"Args:maxNotes":       flags("-max-notes", "-1"),
		"Format:ok":           noChange,
		"Format:format":       noChange,
		"Format:sameFile":     out("song.mid"),
		"Read:ok":             noChange,
		"Read:read":           files("missing.mid"),
		"Read:notRegular":     files("."),
		"Read:tooLarge":       func(c *cliCall) { c.limit = 1 },
		"Convert:ok":          noChange,
		"Convert:fromMIDI":    input([]byte("MThd\x00\x00\x00\x06\x00")),
		"Convert:decode":      input([]byte("not audio")),
		"Convert:noNotes":     input(pcm16WAV(8000, 800)),
		"Convert:fromPCM":     input(pcm16WAV(50, 10)),
		"Encode:ok":           input(a4),
		"Encode:ok+warn":      input(midiSong(t, 480, 45)),
		"Encode:noSteps+warn": input(midiSong(t, 1, 69)),
		"Encode:noSteps":      unreachable("Fit drops a pitched note only with a warning, and FromMIDI and FromPCM give a pitched note or an error"),
		"Encode:midiWrite":    unreachable("midi.Write fails only past 74.5 h, and FromMIDI and FromPCM give at most 24 h"),
		"Write:ok":            noChange,
		"Write:write":         out("missing/out.txt"),
		"Write:write+partial": unreachable("a write fails after some bytes only on a full disk or a like fault, which a test cannot make on each system"),
		"Cli:ok":              noChange,
	}
	defaultLimit := maxInputBytes
	t.Cleanup(func() { maxInputBytes = defaultLimit })
	var usage bytes.Buffer
	cli([]string{"-h"}, io.Discard, &usage)
	const line = `piezotone: .*\n`
	stderrPattern := strings.NewReplacer(", ", "", "usage", regexp.QuoteMeta(usage.String()), "warn", line, "error", line,
		"flagMsg", `flag provided but not defined: .*\n`, "hint", regexp.QuoteMeta(silentHint)+`\n`)
	used := map[string]bool{}
	init.eachPath(nil, func(keys []string, end *cliState) {
		// Step 1: Map each step of the path to a part of the call.
		c := cliCall{files: []string{"song.mid"}, out: "out.txt", input: a4, limit: defaultLimit}
		for _, key := range keys {
			drive := drivers[key]
			if drive == nil {
				t.Fatalf("path %v: no driver for the step %s", keys, key)
			}
			drive(&c)
			used[key] = true
		}
		if c.unreachable != "" {
			return
		}
		// Step 2: Make the files and run the CLI.
		if err := errors.Join(os.WriteFile("song.mid", c.input, 0o600), os.WriteFile("out.txt", []byte("old\n"), 0o600)); err != nil {
			t.Fatal(err)
		}
		maxInputBytes = c.limit
		args := slices.Concat([]string{"-o", c.out}, c.flags, c.files)
		var stdout, stderr bytes.Buffer
		code := cli(args, &stdout, &stderr)
		// Step 3: Compare the end state with the model.
		wantStderr := regexp.MustCompile("^" + stderrPattern.Replace(end.stderr) + "$")
		got, _ := os.ReadFile("out.txt")
		wroteOutput := string(got) != "old\n"
		gotInput, _ := os.ReadFile("song.mid")
		if strconv.Itoa(code) != end.exit || wroteOutput != (end.output == "full") || len(got) == 0 || !bytes.Equal(gotInput, c.input) || stdout.Len() > 0 ||
			!wantStderr.MatchString(stderr.String()) {
			t.Errorf("path %v, args %q: exit %d, output written %t, stdout %q, stderr %q; the model ends with exit %s, output %s, stderr %s",
				keys, args, code, wroteOutput, stdout.String(), stderr.String(), end.exit, end.output, end.stderr)
		}
	})
	for key := range drivers {
		if !used[key] {
			t.Errorf("the driver of %s is for no step of the model", key)
		}
	}
}

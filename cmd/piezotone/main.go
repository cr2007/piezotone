// Command piezotone turns a MIDI or audio file into a one-voice melody for a
// piezo buzzer.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/cr2007/piezotone"
	"github.com/cr2007/piezotone/midi"
	"github.com/cr2007/piezotone/opendisplay"
	"github.com/cr2007/piezotone/rtttl"
)

const usage = `Usage: piezotone [-format opendisplay|rtttl|midi] [-o FILE] [flags] FILE

piezotone reads a MIDI, WAV, MP3, FLAC or Ogg Vorbis file and writes a
melody with one voice for a piezo buzzer.

Formats:
  opendisplay  the melody notation of "opendisplay buzz -melody" (default):
                 opendisplay buzz -melody "$(piezotone song.mid)"
  rtttl        a Nokia RTTTL ringtone, for example for Arduino or ESPHome
  midi         a standard MIDI file with one voice

MIDI: piezotone plays the tune: a track named like a lead (Vocal, Melody),
else the busiest part that plays one note at a time above middle C, else the
part with the most notes. It skips the drums on channel 9. When notes
overlap, the highest note plays.

Audio: piezotone follows the loudest voice. It works for a whistle, a
single instrument or a ringtone, also over a quieter backing chord or bass.
It does not work when no one voice is clearly the loudest. -drums keeps the
beat of sparse drums.

FILE: a regular file of at most 2 GiB, not a pipe or a device.

opendisplay: the buzzer plays 403 to 11840 Hz, in steps of 5 ms. piezotone
moves notes by octaves into this range and writes what it changed to
stderr. By default it does not cut the melody, because opendisplay buzz
sends a long melody as several frames. With -max-notes N, it cuts the
melody at N notes and 30 s.

Flags:
`

const hint = `Speech, noise and drums have no stable pitch.
For a rough pitch, try -voicing 2.5 to 2.
A piezo plays square-wave tones only.`

const silentHint = "The audio is silent."

// maxInputBytes is the largest input file that run reads: 2 GiB, or 1 byte
// less on a 32-bit build, where a slice cannot be longer. The
// largest common input that the 30 min audio limit allows, a stereo WAV
// of 64-bit float at 48 kHz, is 1.4 GB. A MIDI file is much smaller.
var maxInputBytes int64 = min(2<<30, math.MaxInt)

// main runs the command with the process arguments and exits with its status.
func main() { os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr)) }

var errFlagPrinted = errors.New("the flag package printed the error")

// cli runs the command and returns its exit status: 0 for success or help,
// 2 for an error. It prints the error to stderr with file names in quotes,
// and a hint when the input gives no notes.
func cli(args []string, stdout, stderr io.Writer) int {
	err := run(args, stdout, stderr)
	var file *os.PathError
	if errors.As(err, &file) {
		err = fmt.Errorf("%s %q: %w", file.Op, file.Path, file.Err)
	}
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case !errors.Is(err, errFlagPrinted):
		fmt.Fprintln(stderr, "piezotone:", strings.TrimPrefix(err.Error(), "piezotone: "))
	}
	var nn *piezotone.NoNotesError
	if errors.As(err, &nn) {
		if silent := math.IsInf(nn.PeakDB, -1); silent {
			fmt.Fprintln(stderr, silentHint)
		} else {
			fmt.Fprintln(stderr, hint)
		}
	}
	return 2
}

// run reads one MIDI or audio file and writes its melody in the -format to
// stdout or to the -o file. It prints the warnings to stderr.
func run(args []string, stdout, stderr io.Writer) error {
	// Step 1: Parse the flags and check the arguments.
	fs := flag.NewFlagSet("piezotone", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage); fs.PrintDefaults() }
	format := fs.String("format", "opendisplay", "output `FORMAT`: opendisplay, rtttl or midi")
	outFile := fs.String("o", "", "write to `FILE`, not to stdout")
	track := fs.Int("track", -1, "MIDI: play track `N` (0 is the first); -1 is any. When -track and -channel are both -1, piezotone picks the tune")
	channel := fs.Int("channel", -1, "MIDI: play channel `N`, 0 to 15 (9 is the drums); -1 is any")
	voicing := fs.Float64("voicing", 3, "audio: a frame has a pitch when its best pitch is `V` times the mean; a lower value finds more notes")
	minNote := fs.Int("min-note", 60, "audio: shortest note in `MS`")
	drums := fs.Bool("drums", false, "audio: strike held notes again on drum hits and tick on hits in rests (good for sparse drums)")
	maxNotes := fs.Int("max-notes", 0, "opendisplay: cut the melody at `N` notes and 30 s, for an opendisplay CLI that sends one frame (104 notes encrypted, 119 plain); 0 keeps all")
	name := fs.String("name", "", "rtttl: tune `NAME`, at most 10 bytes (default: the file name)")
	if err := fs.Parse(args); err != nil {
		return errors.Join(errFlagPrinted, err)
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("give one FILE")
	}
	if *maxNotes < 0 {
		return fmt.Errorf("-max-notes %d is negative; give N > 0 to cut, or 0 to keep all notes", *maxNotes)
	}
	if !(*voicing > 0) {
		return fmt.Errorf("-voicing %v is not above 0; give V > 0, for example 2.5 to find more notes", *voicing)
	}
	if *minNote <= 0 {
		return fmt.Errorf("-min-note %d is not above 0; give MS > 0, for example 30 for shorter notes", *minNote)
	}
	knownFormat := *format == "opendisplay" || *format == "rtttl" || *format == "midi"
	if !knownFormat {
		return fmt.Errorf("unknown format %q; use opendisplay, rtttl or midi", *format)
	}
	if sameFile(*outFile, fs.Arg(0)) {
		return fmt.Errorf("-o %q is the input file; give another output FILE", *outFile)
	}
	// Step 2: Read the file and find its notes.
	data, err := readInput(fs.Arg(0))
	if err != nil {
		return err
	}
	var notes []piezotone.Note
	if piezotone.IsMIDI(data) {
		notes, err = piezotone.FromMIDI(bytes.NewReader(data), piezotone.MIDIOptions{Track: *track, Channel: *channel})
	} else {
		var s []float32
		var rate int
		if s, rate, err = piezotone.Decode(data); err == nil {
			notes, err = piezotone.FromPCM(s, rate, piezotone.PCMOptions{Voicing: *voicing, MinNoteMS: *minNote, Drums: *drums})
		}
	}
	if err != nil {
		return err
	}
	// Step 3: Write the notes in the output format.
	var out bytes.Buffer
	var warns []string
	switch *format {
	case "opendisplay":
		var steps []opendisplay.Step
		fo := opendisplay.FitOptions{MaxNotes: *maxNotes}
		if keepAllForChainedFrames := *maxNotes == 0; keepAllForChainedFrames {
			fo = opendisplay.FitOptions{MaxNotes: math.MaxInt, MaxMS: math.MaxInt}
		}
		steps, warns = opendisplay.Fit(notes, fo)
		if len(steps) == 0 {
			err = errors.New("found no notes that the buzzer can play")
		}
		fmt.Fprintln(&out, opendisplay.Melody(steps))
	case "rtttl":
		if *name == "" {
			*name = strings.TrimSuffix(filepath.Base(fs.Arg(0)), filepath.Ext(fs.Arg(0)))
		}
		var s string
		s, warns = rtttl.Encode(notes, rtttl.Options{Name: *name})
		fmt.Fprintln(&out, s)
	case "midi":
		err = midi.Write(&out, notes)
	}
	// Step 4: Print the warnings, then write the output.
	for _, w := range warns {
		fmt.Fprintln(stderr, "piezotone:", w)
	}
	if err != nil {
		return err
	}
	if *outFile != "" {
		return os.WriteFile(*outFile, out.Bytes(), 0o644)
	}
	_, err = stdout.Write(out.Bytes())
	return err
}

// readInput returns the bytes of the file name. It refuses a file that is
// not regular, such as a FIFO or a device, and a file larger than
// [maxInputBytes], before it reads.
func readInput(name string) ([]byte, error) {
	// Step 1: Check the kind and the size of the file.
	info, err := os.Stat(name)
	switch {
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%q is not a regular file", name)
	case info.Size() > maxInputBytes:
		return nil, fmt.Errorf("%q has %d bytes; the input limit is %d bytes", name, info.Size(), maxInputBytes)
	}
	// Step 2: Read at most the size that Stat gave.
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, info.Size())
	_, err = io.ReadFull(f, data)
	return data, err
}

// sameFile reports whether the paths a and b name the same existing file.
func sameFile(a, b string) bool {
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

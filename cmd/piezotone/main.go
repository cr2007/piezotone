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

opendisplay: the buzzer plays 400 to 12000 Hz, in steps of 5 ms, for at most
30 s and 104 notes. piezotone moves notes by octaves into this range and
cuts what does not fit. It writes what it changed to stderr.

Flags:
`

const hint = `Speech, noise and drums have no stable pitch.
For a rough pitch, try -voicing 2.5 to 2.
A piezo plays square-wave tones only.`

// main runs the command with the process arguments and exits with its status.
func main() { os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr)) }

var errFlagPrinted = errors.New("the flag package printed the error")

// cli runs the command and returns its exit status: 0 for success or help,
// 2 for an error. It prints the error to stderr, and a hint when the input
// gives no notes.
func cli(args []string, stdout, stderr io.Writer) int {
	err := run(args, stdout, stderr)
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case !errors.Is(err, errFlagPrinted):
		fmt.Fprintln(stderr, "piezotone:", strings.TrimPrefix(err.Error(), "piezotone: "))
	}
	var nn *piezotone.NoNotesError
	if errors.As(err, &nn) {
		fmt.Fprintln(stderr, hint)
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
	track := fs.Int("track", -1, "MIDI: play track `N` (0 is the first); -1 picks one")
	channel := fs.Int("channel", -1, "MIDI: play channel `N`, 0 to 15; -1 picks one")
	voicing := fs.Float64("voicing", 3, "audio: a frame has a pitch when its best pitch is `V` times the mean; a lower value finds more notes")
	minNote := fs.Int("min-note", 60, "audio: shortest note in `MS`")
	drums := fs.Bool("drums", false, "audio: strike held notes again on drum hits and tick on hits in rests (good for sparse drums)")
	maxNotes := fs.Int("max-notes", 0, "opendisplay: cut the melody at `N` notes and 30 s, for an opendisplay CLI that sends one frame (104 notes encrypted, 119 plain); 0 keeps all")
	name := fs.String("name", "", "rtttl: tune `NAME`, at most 10 characters (default: the file name)")
	if err := fs.Parse(args); err != nil {
		return errors.Join(errFlagPrinted, err)
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("give one FILE")
	}
	knownFormat := *format == "opendisplay" || *format == "rtttl" || *format == "midi"
	if !knownFormat {
		return fmt.Errorf("unknown format %q; use opendisplay, rtttl or midi", *format)
	}
	// Step 2: Read the file and find its notes.
	data, err := os.ReadFile(fs.Arg(0))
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

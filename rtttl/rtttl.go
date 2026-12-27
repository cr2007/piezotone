// Package rtttl writes notes in the Nokia RTTTL (Ring Tone Text Transfer
// Language) format, for example "JingleBell:d=8,o=5,b=112:32p,a,a,4a".
//
// Source: the RTTTL specification at
// https://www.mobilefish.com/tutorials/rtttl/rtttl_quickguide_specification.html
// It gives the three sections, the durations 1 to 32, the octaves 4 to 7
// (octave 4: A is 440 Hz), the allowed tempos, the dot after the octave and
// a name of at most 10 characters. A beat is a quarter note, as in common
// RTTTL players.
package rtttl

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cr2007/piezotone"
	"github.com/cr2007/piezotone/internal/octaverule"
)

// Tempos are the allowed beats per minute of the specification.
var Tempos = []int{25, 28, 31, 35, 40, 45, 50, 56, 63, 70, 80, 90, 100, 112, 125, 140,
	160, 180, 200, 225, 250, 285, 320, 355, 400, 450, 500, 565, 635, 715, 800, 900}

// MinOctave and MaxOctave are the octave range of the specification.
const MinOctave, MaxOctave = 4, 7

// maxNameBytes is the longest tune name of the specification, in bytes.
const maxNameBytes = 10

var names = [12]string{"c", "c#", "d", "d#", "e", "f", "f#", "g", "g#", "a", "a#", "b"}

// Options set the header. A BPM of 0 or less picks the tempo from Tempos
// that fits the note lengths best. A BPM of 1 to 24 becomes 25, and one
// above 900 becomes 900. An empty Name is "piezotone".
type Options struct {
	Name string
	BPM  int
}

type token struct {
	midi, dur int
	dot       bool
}

// Encode writes notes as RTTTL. It moves the melody by the fewest whole octaves
// that put its duration-weighted median note in octaves 4 to 7, and folds the
// other notes into range. It cuts a melody longer than
// [piezotone.MaxMelody]. The warnings tell what it changed. It also rounds
// each length to what RTTTL can write at the tempo, without a warning.
func Encode(notes []piezotone.Note, o Options) (string, []string) {
	// Step 1: Make the name, cut the melody and pick the tempo.
	name, warns := headerName(o.Name)
	notes, cut := piezotone.Cut(notes, piezotone.MaxMelody)
	if cut {
		warns = append(warns, fmt.Sprintf("cut the melody at %v h", piezotone.MaxMelody.Hours()))
	}
	bpm := o.BPM
	if slowest := Tempos[0]; 0 < bpm && bpm < slowest {
		warns = append(warns, fmt.Sprintf("set the tempo to %d BPM: %d is slower than the slowest tempo", slowest, bpm))
		bpm = slowest
	}
	if fastest := Tempos[len(Tempos)-1]; bpm > fastest {
		warns = append(warns, fmt.Sprintf("set the tempo to %d BPM: %d is faster than the fastest tempo", fastest, bpm))
		bpm = fastest
	}
	if bpm <= 0 {
		best := math.Inf(1)
		for _, b := range Tempos {
			if e := tempoError(notes, b); e < best {
				bpm, best = b, e
			}
		}
	}
	// Step 2: Move the notes into range and split them into tokens.
	midi, moveWarns := moveIntoRange(notes)
	warns = append(warns, moveWarns...)
	var toks []token
	for i, n := range notes {
		for _, l := range lengths(n.Duration, bpm) {
			toks = append(toks, token{midi[i], l.dur, l.dot})
		}
	}
	// Step 3: Write the header and the tokens.
	d, oct := mostCommonLengthAndOctave(toks)
	var b strings.Builder
	fmt.Fprintf(&b, "%s:d=%d,o=%d,b=%d:", name, d, oct, bpm)
	for i, t := range toks {
		if i > 0 {
			b.WriteByte(',')
		}
		if t.dur != d {
			b.WriteString(strconv.Itoa(t.dur))
		}
		if t.midi == piezotone.Rest {
			b.WriteByte('p')
		} else {
			b.WriteString(names[t.midi%12])
			if o := octave(t.midi); o != oct {
				b.WriteString(strconv.Itoa(o))
			}
		}
		if t.dot {
			b.WriteByte('.')
		}
	}
	return b.String(), warns
}

type length struct {
	dur int
	dot bool
}

// ns returns how long l plays, in nanoseconds, when a whole note plays whole ns.
func (l length) ns(whole float64) float64 {
	v := whole / float64(l.dur)
	if l.dot {
		v *= 1.5
	}
	return v
}

// headerName returns s as the tune name of the header, and a warning when it
// cuts s. It drops colons and control characters (C0, DEL and C1, also a C1
// that two kept bytes form), so that a file name cannot send escape codes to
// a terminal. It keeps invalid UTF-8 bytes. An empty name becomes
// "piezotone". A name past [maxNameBytes] loses the letter that does not fit.
func headerName(s string) (string, []string) {
	// Step 1: Drop colons and control characters.
	out := make([]byte, 0, len(s))
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if r != ':' && !unicode.IsControl(r) {
			out = append(out, s[:n]...)
			if last, m := utf8.DecodeLastRune(out); unicode.IsControl(last) {
				out = out[:len(out)-m]
			}
		}
		s = s[n:]
	}
	// Step 2: Use the default name, or cut before a split letter.
	name := string(out)
	if name == "" {
		return "piezotone", nil
	}
	if len(name) <= maxNameBytes {
		return name, nil
	}
	cut := maxNameBytes
	for cut > 0 && !utf8.RuneStart(name[cut]) {
		cut--
	}
	name = name[:cut]
	return name, []string{fmt.Sprintf("cut the name to %q: the limit is %d bytes", name, maxNameBytes)}
}

// lengths returns the RTTTL lengths that play d at bpm. A note longer than a
// dotted whole note gets more than one length, because RTTTL has no tie.
func lengths(d time.Duration, bpm int) []length {
	whole := 4 * float64(time.Minute) / float64(bpm)
	var out []length
	for left := float64(d); ; {
		best, bestErr := length{32, false}, math.Inf(1)
		for _, dur := range []int{1, 2, 4, 8, 16, 32} {
			for _, dot := range []bool{false, true} {
				l := length{dur, dot}
				if e := math.Abs(left - l.ns(whole)); e < bestErr {
					best, bestErr = l, e
				}
			}
		}
		out = append(out, best)
		dottedWhole := whole * 1.5
		if left <= dottedWhole {
			return out
		}
		left -= dottedWhole
	}
}

// costPerExtraPiece is the tempo error that each extra token of a note adds.
const costPerExtraPiece = 100 * time.Millisecond

// tempoError returns how far the RTTTL lengths at bpm are from the note
// durations, in nanoseconds, plus [costPerExtraPiece] for each extra token.
func tempoError(notes []piezotone.Note, bpm int) float64 {
	whole := 4 * float64(time.Minute) / float64(bpm)
	e := 0.0
	for _, n := range notes {
		ls := lengths(n.Duration, bpm)
		e += float64(len(ls)-1) * float64(costPerExtraPiece)
		got := 0.0
		for _, l := range ls {
			got += l.ns(whole)
		}
		e += math.Abs(got - float64(n.Duration))
	}
	return e
}

// octave returns the RTTTL octave of the MIDI note number midi.
func octave(midi int) int { return midi/12 - 1 }

const lowestInRange, highestInRange = 12 * (MinOctave + 1), 12*(MaxOctave+2) - 1

// moveIntoRange returns the MIDI note of each note after the octave rule of
// [octaverule.Move] with octaves [MinOctave] to [MaxOctave], and the warnings.
func moveIntoRange(notes []piezotone.Note) ([]int, []string) {
	// Step 1: Move the pitched notes into range.
	ps := make([]octaverule.Pitch, len(notes))
	for i, n := range notes {
		ps[i] = octaverule.Pitch{Value: n.MIDI, Weight: int64(n.Duration), Rest: n.MIDI == piezotone.Rest}
	}
	shift, folded := octaverule.Move(ps, octaverule.Range{Lo: lowestInRange, Hi: highestInRange, PerOctave: 12})
	// Step 2: Collect the notes and the warnings.
	var warns []string
	if shift != 0 {
		warns = append(warns, fmt.Sprintf("moved the melody by %+d octave(s) into octaves %d to %d", shift, MinOctave, MaxOctave))
	}
	if folded > 0 {
		warns = append(warns, fmt.Sprintf("moved %d note(s) by octaves into octaves %d to %d", folded, MinOctave, MaxOctave))
	}
	midi := make([]int, len(notes))
	for i, p := range ps {
		midi[i] = p.Value
	}
	return midi, warns
}

// mostCommonLengthAndOctave returns the most common length and octave of
// toks, for the defaults of the header.
func mostCommonLengthAndOctave(toks []token) (dur, oct int) {
	var durs [33]int
	var octsFromMinus1 [11]int
	for _, t := range toks {
		durs[t.dur]++
		if t.midi != piezotone.Rest {
			octsFromMinus1[octave(t.midi)+1]++
		}
	}
	return mostCommon(durs[:], 0, 4), mostCommon(octsFromMinus1[:], -1, 6)
}

// mostCommon returns the key with the highest count, the smallest such key on
// a tie, or def when all counts are 0. The count of key k is count[k-first].
func mostCommon(count []int, first, def int) int {
	best, n := def, 0
	for i, c := range count {
		if c > n {
			best, n = i+first, c
		}
	}
	return best
}

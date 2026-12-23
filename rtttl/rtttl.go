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
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cr2007/piezotone"
)

// Tempos are the allowed beats per minute of the specification.
var Tempos = []int{25, 28, 31, 35, 40, 45, 50, 56, 63, 70, 80, 90, 100, 112, 125, 140,
	160, 180, 200, 225, 250, 285, 320, 355, 400, 450, 500, 565, 635, 715, 800, 900}

// MinOctave and MaxOctave are the octave range of the specification.
const MinOctave, MaxOctave = 4, 7

var names = [12]string{"c", "c#", "d", "d#", "e", "f", "f#", "g", "g#", "a", "a#", "b"}

// Options set the header. A zero BPM picks the tempo from Tempos that fits
// the note lengths best. An empty Name is "piezotone".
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
// other notes into range. The warnings tell what it changed.
func Encode(notes []piezotone.Note, o Options) (string, []string) {
	// Step 1: Drop colons and control characters, set the default, cut.
	var warns []string
	name := cleanName(o.Name)
	if name == "" {
		name = "piezotone"
	}
	if len(name) > 10 {
		cut := 10
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut--
		}
		name = name[:cut]
		warns = append(warns, fmt.Sprintf("cut the name to %q: the limit is 10 characters", name))
	}
	// Step 2: Pick the tempo that fits the note lengths best.
	bpm := o.BPM
	if bpm <= 0 {
		best := math.Inf(1)
		for _, b := range Tempos {
			if e := tempoError(notes, b); e < best {
				bpm, best = b, e
			}
		}
	}
	// Step 3: Move the notes into range and split them into tokens.
	shift := 0
	if med, ok := weightedMedianMIDI(notes); ok {
		shift = octavesIntoRange(med)
	}
	if shift != 0 {
		warns = append(warns, fmt.Sprintf("moved the melody by %+d octave(s) into octaves %d to %d", shift, MinOctave, MaxOctave))
	}
	var toks []token
	folded := 0
	for _, n := range notes {
		m := n.MIDI
		if m != piezotone.Rest {
			m += 12 * shift
			if fold := octavesIntoRange(m); fold != 0 {
				m += 12 * fold
				folded++
			}
		}
		for _, l := range lengths(n.Duration, bpm) {
			toks = append(toks, token{m, l.dur, l.dot})
		}
	}
	if folded > 0 {
		warns = append(warns, fmt.Sprintf("moved %d note(s) by octaves into octaves %d to %d", folded, MinOctave, MaxOctave))
	}
	// Step 4: Write the header and the tokens.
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

// cleanName returns s without colons and control characters (C0, DEL and
// C1), so that a file name cannot send escape codes to a terminal. It keeps
// invalid UTF-8 bytes. When a kept byte forms a C1 control with the byte
// before it, for example "\xc2" and "\x85" after a removed colon, it drops
// that control too.
func cleanName(s string) string {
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
	return string(out)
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
				v := whole / float64(dur)
				if dot {
					v *= 1.5
				}
				if e := math.Abs(left - v); e < bestErr {
					best, bestErr = length{dur, dot}, e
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

// tempoError returns how far the RTTTL lengths at bpm are from the note
// durations, in nanoseconds, plus 100 ms for each extra token.
func tempoError(notes []piezotone.Note, bpm int) float64 {
	whole := 4 * float64(time.Minute) / float64(bpm)
	e := 0.0
	for _, n := range notes {
		got := 0.0
		ls := lengths(n.Duration, bpm)
		const costPerExtraPiece = 100 * time.Millisecond
		e += float64(len(ls)-1) * float64(costPerExtraPiece)
		for _, l := range ls {
			v := whole / float64(l.dur)
			if l.dot {
				v *= 1.5
			}
			got += v
		}
		e += math.Abs(got - float64(n.Duration))
	}
	return e
}

// octave returns the RTTTL octave of the MIDI note number midi.
func octave(midi int) int { return midi/12 - 1 }

const lowestInRange, highestInRange = 12 * (MinOctave + 1), 12*(MaxOctave+2) - 1

// octavesIntoRange returns the fewest whole octaves that move the MIDI note m
// into octaves [MinOctave] to [MaxOctave]: positive for up, negative for down.
func octavesIntoRange(m int) int {
	switch {
	case m < lowestInRange:
		return (lowestInRange - m + 11) / 12
	case m > highestInRange:
		return -((m - highestInRange + 11) / 12)
	}
	return 0
}

// weightedMedianMIDI returns the duration-weighted median MIDI note of the
// pitched notes, and reports whether notes has a pitched note.
func weightedMedianMIDI(notes []piezotone.Note) (int, bool) {
	var pitched []piezotone.Note
	var total time.Duration
	for _, n := range notes {
		if n.MIDI != piezotone.Rest {
			pitched = append(pitched, n)
			total += n.Duration
		}
	}
	slices.SortStableFunc(pitched, func(a, b piezotone.Note) int { return a.MIDI - b.MIDI })
	var acc time.Duration
	for _, n := range pitched {
		if acc += n.Duration; 2*acc >= total {
			return n.MIDI, true
		}
	}
	return 0, false
}

// mostCommonLengthAndOctave returns the most common length and octave of
// toks, for the defaults of the header.
func mostCommonLengthAndOctave(toks []token) (dur, oct int) {
	durs, octs := map[int]int{}, map[int]int{}
	for _, t := range toks {
		durs[t.dur]++
		if t.midi != piezotone.Rest {
			octs[octave(t.midi)]++
		}
	}
	return mostCommon(durs, 4), mostCommon(octs, 6)
}

// mostCommon returns the key with the highest count, the smallest such key on
// a tie, or def when count is empty.
func mostCommon(count map[int]int, def int) int {
	best, n := def, 0
	for k, c := range count {
		moreCommon := c > n
		tieWithSmaller := c == n && k < best
		if moreCommon || tieWithSmaller {
			best, n = k, c
		}
	}
	return best
}

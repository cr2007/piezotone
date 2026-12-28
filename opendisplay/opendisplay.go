// Package opendisplay fits notes to the buzzer of an OpenDisplay device and
// writes the melody notation that "opendisplay buzz -melody" of
// github.com/cr2007/go-opendisplay accepts.
package opendisplay

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cr2007/piezotone"
	"github.com/cr2007/piezotone/internal/octaverule"
)

// Buzzer limits of OpenDisplay firmware 2.x. Source: go-opendisplay
// docs/research.md section 5 (frequency table 5.2, duration 5.3, steps per
// frame 5.4 and 5.9, waveform 5.7), from firmware src/buzzer_control.cpp.
const (
	MinIndex, MaxIndex = 117, 234 // 403 Hz to 11840 Hz
	UnitMS             = 5        // time unit of one step
	MaxNoteMS          = 1275     // 255 units
	MaxPlayMS          = 30000    // the firmware stops one play after 30 s
	MaxNotesSealed     = 104      // steps in one frame of an encrypted session
)

// rangeHz gives the frequencies of [MinIndex] and [MaxIndex] in a warning.
const rangeHz = "403 to 11840 Hz"

// Step is one buzzer step. Index is the firmware frequency index:
// 13.75 Hz * 2^(Index/24), 24 steps per octave (50 cents). A rest has no pitch.
type Step struct {
	Index int
	Rest  bool
	MS    int
}

// MIDIIndex is the firmware index of a MIDI note number: MIDI 69 (A4) is index 120.
func MIDIIndex(m int) int { return 2*m - 18 }

const c0Index = 6

var noteNames = [12]string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}

// Melody writes notes as NAME:MS tokens, for example "A4:200 R:50 G4+:5".
// "+" marks a quarter tone above the note.
func Melody(notes []Step) string {
	tok := make([]string, len(notes))
	for i, n := range notes {
		tok[i] = noteName(n) + ":" + strconv.Itoa(n.MS)
	}
	return strings.Join(tok, " ")
}

// noteName returns the melody name of n: "R" for a rest, the note and octave
// with "+" for a quarter tone, or the bare index below C0.
func noteName(n Step) string {
	switch {
	case n.Rest:
		return "R"
	case n.Index < c0Index:
		return strconv.Itoa(n.Index)
	}
	r := n.Index - c0Index
	s := noteNames[r%24/2] + strconv.Itoa(r/24)
	if r%2 == 1 {
		s += "+"
	}
	return s
}

// FitOptions sets the limits of Fit. Zero values use MaxNotesSealed and MaxPlayMS.
type FitOptions struct {
	MaxNotes int
	MaxMS    int
}

// Fit makes notes playable on the buzzer. It moves the melody by the fewest
// whole octaves that put its median note in range and folds the other notes
// into range. It puts the note boundaries on the 5 ms grid, merges rests, removes
// rests at the start and the end, and puts a 5 ms rest between two equal
// notes so that both sound. It splits notes longer than 1275 ms and cuts the
// melody at MaxNotes or MaxMS, and always at [piezotone.MaxMelody]. The
// warnings tell what Fit changed or dropped.
func Fit(notes []piezotone.Note, o FitOptions) ([]Step, []string) {
	// Step 1: Cut the melody at MaxMelody.
	var warns []string
	notes, cut := piezotone.Cut(notes, piezotone.MaxMelody)
	if cut {
		warns = append(warns, fmt.Sprintf("cut the melody at %v h", piezotone.MaxMelody.Hours()))
	}
	// Step 2: Make the steps and fit them.
	steps := make([]Step, len(notes))
	var below1MS time.Duration
	for i, n := range notes {
		d := max(n.Duration, 0) + below1MS
		below1MS = d % time.Millisecond
		ms := int(d.Milliseconds())
		steps[i] = Step{Rest: true, MS: ms}
		if n.MIDI != piezotone.Rest {
			steps[i] = Step{Index: MIDIIndex(n.MIDI), MS: ms}
		}
	}
	fitted, fitWarns := fit(steps, o)
	return fitted, slices.Concat(warns, fitWarns)
}

// fit does the work of [Fit] on steps. Zero limits in o become
// [MaxNotesSealed] and [MaxPlayMS].
func fit(notes []Step, o FitOptions) ([]Step, []string) {
	if o.MaxNotes <= 0 {
		o.MaxNotes = MaxNotesSealed
	}
	if o.MaxMS <= 0 {
		o.MaxMS = MaxPlayMS
	}
	o.MaxMS -= o.MaxMS % UnitMS
	inRange, warns := shiftIntoRange(notes)
	gridded, gridWarns := onGrid(inRange)
	steps, cutWarns := splitAndCut(trimRests(gridded), o)
	return trimRests(steps), slices.Concat(warns, gridWarns, cutWarns)
}

const indexesPerOctave = 24

// shiftIntoRange moves the notes into [MinIndex] to [MaxIndex] by the octave
// rule of [octaverule.Move]. The warnings tell what moved.
func shiftIntoRange(notes []Step) ([]Step, []string) {
	// Step 1: Move the pitched notes into range.
	ps := make([]octaverule.Pitch, len(notes))
	for i, n := range notes {
		ps[i] = octaverule.Pitch{Value: n.Index, Weight: int64(n.MS), Rest: n.Rest}
	}
	octaves, folded := octaverule.Move(ps, octaverule.Range{Lo: MinIndex, Hi: MaxIndex, PerOctave: indexesPerOctave})
	// Step 2: Collect the notes and the warnings.
	var warns []string
	if octaves != 0 {
		dir, by := "up", octaves
		if octaves < 0 {
			dir, by = "down", -octaves
		}
		warns = append(warns, fmt.Sprintf("moved the melody %s by %d octave(s) into %s", dir, by, rangeHz))
	}
	if folded > 0 {
		warns = append(warns, fmt.Sprintf("moved %d note(s) by octaves into %s", folded, rangeHz))
	}
	var out []Step
	for i, n := range notes {
		n.Index = ps[i].Value
		out = append(out, n)
	}
	return out, warns
}

// onGrid puts the note boundaries on the 5 ms grid. It drops notes that become
// 0 ms, merges rests that touch and puts a 5 ms rest between two equal notes.
func onGrid(notes []Step) ([]Step, []string) {
	t, end, short := 0, 0, 0
	var q []Step
	for _, n := range notes {
		// Step 1: Round the end of the note to the grid.
		t += n.MS
		boundary := int(math.Round(float64(t)/UnitMS)) * UnitMS
		n.MS, end = boundary-end, boundary
		// Step 2: Drop, merge, separate or keep the note.
		var prev Step
		hasPrev := len(q) > 0
		if hasPrev {
			prev = q[len(q)-1]
		}
		restAfterRest := hasPrev && n.Rest && prev.Rest
		sameNoteAgain := hasPrev && !n.Rest && !prev.Rest && prev.Index == n.Index && prev.MS > UnitMS
		switch {
		case n.MS == 0:
			if !n.Rest {
				short++
			}
		case restAfterRest:
			q[len(q)-1].MS += n.MS
		case sameNoteAgain:
			q[len(q)-1].MS -= UnitMS
			q = append(q, Step{Rest: true, MS: UnitMS}, n)
		default:
			q = append(q, n)
		}
	}
	// Step 3: Warn about the dropped notes.
	if short == 0 {
		return q, nil
	}
	return q, []string{fmt.Sprintf("dropped %d note(s) shorter than %d ms", short, UnitMS)}
}

// splitAndCut splits notes longer than [MaxNoteMS] and cuts the melody at
// o.MaxNotes steps and o.MaxMS. The warning tells what the cut dropped.
func splitAndCut(notes []Step, o FitOptions) ([]Step, []string) {
	var res []Step
	total, cutNotes, cutMS := 0, 0, 0
	for _, n := range notes {
		for n.MS > 0 {
			// Step 1: Drop the rest of the note past the limits.
			if len(res) >= o.MaxNotes || total >= o.MaxMS {
				cutNotes += (n.MS-1)/MaxNoteMS + 1
				cutMS += n.MS
				break
			}
			// Step 2: Take the next piece and shorten it at MaxMS.
			piece := n
			piece.MS = min(n.MS, MaxNoteMS)
			n.MS -= piece.MS
			if total+piece.MS > o.MaxMS {
				cutMS += total + piece.MS - o.MaxMS
				piece.MS = o.MaxMS - total
			}
			total += piece.MS
			res = append(res, piece)
		}
	}
	// Step 3: Warn about the cut.
	if cutMS == 0 {
		return res, nil
	}
	return res, []string{fmt.Sprintf("dropped the last %.1f s (%d note(s)): one play holds at most %d note(s) and %d s",
		float64(cutMS)/1000, cutNotes, o.MaxNotes, o.MaxMS/1000)}
}

// trimRests returns n without the rests at its start and end.
func trimRests(n []Step) []Step {
	for len(n) > 0 && n[0].Rest {
		n = n[1:]
	}
	for len(n) > 0 && n[len(n)-1].Rest {
		n = n[:len(n)-1]
	}
	return n
}

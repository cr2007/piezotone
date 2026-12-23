// Package octaverule holds the octave rule that rtttl and opendisplay share
// (docs/adr/0005 and docs/adr/0006): move the melody by the fewest whole
// octaves that put its duration-weighted median note in range, then fold each
// note that is still out of range by whole octaves.
package octaverule

import "slices"

// Pitch is one note as the octave rule sees it. Value is on a scale with
// [Range.PerOctave] steps per octave. Weight is the duration of the note. A
// rest has no pitch and does not move.
type Pitch struct {
	Value  int
	Weight int64
	Rest   bool
}

// Range is the playable range Lo to Hi of a device, both included, on a scale
// with PerOctave steps per octave.
type Range struct {
	Lo, Hi, PerOctave int
}

// Move moves the pitched notes of ps in place into r. It returns the octaves
// that the whole melody moved (positive for up) and the number of notes that
// then moved on their own.
func Move(ps []Pitch, r Range) (shift, folded int) {
	// Step 1: Move the melody by the octaves of its median.
	if med, ok := weightedMedian(ps); ok {
		shift = r.octavesInto(med)
	}
	// Step 2: Fold each note that is still out of range.
	for i := range ps {
		if ps[i].Rest {
			continue
		}
		ps[i].Value += r.PerOctave * shift
		if fold := r.octavesInto(ps[i].Value); fold != 0 {
			ps[i].Value += r.PerOctave * fold
			folded++
		}
	}
	return shift, folded
}

// octavesInto returns the fewest whole octaves that move v into r: positive
// for up, negative for down.
func (r Range) octavesInto(v int) int {
	switch {
	case v < r.Lo:
		return (r.Lo - v + r.PerOctave - 1) / r.PerOctave
	case v > r.Hi:
		return -((v - r.Hi + r.PerOctave - 1) / r.PerOctave)
	}
	return 0
}

// weightedMedian returns the weighted median value of the pitched notes of
// ps, and reports whether ps has a pitched note.
func weightedMedian(ps []Pitch) (int, bool) {
	var pitched []Pitch
	var total int64
	for _, p := range ps {
		if !p.Rest {
			pitched = append(pitched, p)
			total += p.Weight
		}
	}
	slices.SortStableFunc(pitched, func(a, b Pitch) int { return a.Value - b.Value })
	var acc int64
	for _, p := range pitched {
		if acc += p.Weight; 2*acc >= total {
			return p.Value, true
		}
	}
	return 0, false
}

//go:build ignore

// gen writes the synthetic inputs of TestGolden to testdata/in. Run it from
// cmd/piezotone with "go run testdata/gen.go". It needs ffmpeg for the MP3, FLAC
// and Ogg Vorbis copies of tune.wav.
package main

import (
	"bytes"
	"encoding/binary"
	"log"
	"math"
	"os"
	"os/exec"

	"gitlab.com/gomidi/midi/v2"
	"gitlab.com/gomidi/midi/v2/smf"
)

// main writes song.mid and tune.wav to testdata/in, and the MP3, FLAC and
// Ogg Vorbis copies of tune.wav with ffmpeg.
func main() {
	if err := os.MkdirAll("testdata/in", 0o755); err != nil {
		log.Fatal(err)
	}
	write("testdata/in/song.mid", song())
	write("testdata/in/tune.wav", tune())
	for _, c := range [][]string{
		{"-c:a", "libmp3lame", "-b:a", "64k", "testdata/in/tune.mp3"},
		{"-c:a", "flac", "testdata/in/tune.flac"},
		{"-ac", "2", "-c:a", "vorbis", "-strict", "-2", "testdata/in/tune.ogg"},
	} {
		args := append([]string{"-y", "-loglevel", "error", "-i", "testdata/in/tune.wav", "-map_metadata", "-1", "-bitexact"}, c...)
		if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			log.Fatalf("ffmpeg %v: %v\n%s", c, err, out)
		}
	}
}

// write writes b to the file name and stops the program on an error.
func write(name string, b []byte) {
	if err := os.WriteFile(name, b, 0o644); err != nil {
		log.Fatal(err)
	}
}

// song returns a MIDI file of four tracks: two tempos, chords with more
// notes than the tune, the tune, and drums with the most notes.
func song() []byte {
	// Step 1: Make the tempo, chord and drum tracks.
	var tempo, chordsWithMoreNotesThanTheTune, drumsWithTheMostNotes smf.Track
	tempo.Add(0, smf.MetaTempo(100))
	tempo.Add(7680, smf.MetaTempo(140))
	tempo.Close(0)
	for range 16 {
		for _, k := range []uint8{48, 52, 55} {
			chordsWithMoreNotesThanTheTune.Add(0, midi.NoteOn(1, k, 70))
		}
		chordsWithMoreNotesThanTheTune.Add(960, midi.NoteOff(1, 48))
		chordsWithMoreNotesThanTheTune.Add(0, midi.NoteOff(1, 52))
		chordsWithMoreNotesThanTheTune.Add(0, midi.NoteOff(1, 55))
	}
	chordsWithMoreNotesThanTheTune.Close(0)
	for range 64 {
		drumsWithTheMostNotes.Add(0, midi.NoteOn(9, 36, 100))
		drumsWithTheMostNotes.Add(240, midi.NoteOff(9, 36))
	}
	drumsWithTheMostNotes.Close(0)
	// Step 2: Write the tempo and chord tracks, and set the count to 4.
	s := smf.New()
	s.TimeFormat = smf.MetricTicks(480)
	for _, tr := range []smf.Track{tempo, chordsWithMoreNotesThanTheTune} {
		if err := s.Add(tr); err != nil {
			log.Fatal(err)
		}
	}
	var b bytes.Buffer
	if _, err := s.WriteTo(&b); err != nil {
		log.Fatal(err)
	}
	head := b.Bytes()
	const trackCountOffset, tempoChordsTuneDrums = 10, 4
	binary.BigEndian.PutUint16(head[trackCountOffset:], tempoChordsTuneDrums)
	// Step 3: Append the tune and the drum track.
	var dr bytes.Buffer
	d := smf.New()
	d.TimeFormat = smf.MetricTicks(480)
	if err := d.Add(drumsWithTheMostNotes); err != nil {
		log.Fatal(err)
	}
	if _, err := d.WriteTo(&dr); err != nil {
		log.Fatal(err)
	}
	const smfHeaderLen = 14
	drumChunk := dr.Bytes()[smfHeaderLen:]
	return append(append(head, unnamedTuneWithRunningStatusAfterLyrics()...), drumChunk...)
}

// unnamedTuneWithRunningStatusAfterLyrics returns the MTrk chunk of the
// tune. It has no track name, and its notes use running status, also after
// a lyric meta event.
func unnamedTuneWithRunningStatusAfterLyrics() []byte {
	// Step 1: Write each event after its delta time as a VLQ.
	var t []byte
	ev := func(delta uint32, b ...byte) {
		var v []byte
		for v = []byte{byte(delta & 0x7F)}; delta > 0x7F; v = append([]byte{byte(delta&0x7F | 0x80)}, v...) {
			delta >>= 7
		}
		t = append(append(t, v...), b...)
	}
	const b4, c5, d5, e5, f5, g5 = 71, 72, 74, 76, 77, 79
	const noteOnCh0, quarter, eighth = 0x90, 480, 240
	on := func(delta uint32, key byte) { ev(delta, key, 100) }
	off := func(delta uint32, key byte) { ev(delta, key, 0) }
	// Step 2: Play the tune twice, with status bytes left out.
	for range 2 {
		ev(0, noteOnCh0, c5, 100)
		ev(0, 0xFF, 0x05, 1, 'a')
		off(quarter, c5)
		ev(0, noteOnCh0, d5, 100)
		off(quarter, d5)
		on(0, e5)
		on(eighth, g5)
		off(eighth, g5)
		off(eighth, e5)
		restThenSameNoteTwice := quarter
		on(uint32(restThenSameNoteTwice), e5)
		off(quarter, e5)
		on(0, e5)
		off(quarter, e5)
		on(0, f5)
		off(eighth, f5)
		on(0, d5)
		off(eighth, d5)
		longerThanOneBuzzerStep := 4 * quarter
		on(0, c5)
		off(uint32(longerThanOneBuzzerStep), c5)
		on(0, b4)
		off(quarter, b4)
	}
	// Step 3: End the track and add the chunk header.
	ev(0, 0xFF, 0x2F, 0)
	return append(binary.BigEndian.AppendUint32([]byte("MTrk"), uint32(len(t))), t...)
}

// tune returns a 16 kHz mono 16-bit WAV of the melody with harmonics, over a
// quieter C3 and G3 and with two noise hits at 1.6 s and 1.9 s.
func tune() []byte {
	// Step 1: Play the melody with an attack and a release.
	const rate = 16000
	type tone struct {
		midi float64
		ms   int
	}
	const rest = -1
	melody := []tone{{72, 300}, {74, 300}, {76, 300}, {76, 300}, {rest, 200}, {79, 900}, {77, 250}, {76, 250}, {74, 250}, {72, 750}}
	var s []float64
	phase := 0.0
	for _, n := range melody {
		ns := n.ms * rate / 1000
		for i := range ns {
			v := 0.0
			if n.midi != rest {
				phase += 2 * math.Pi * 440 * math.Pow(2, (n.midi-69)/12) / rate
				const attackS, releaseS = 0.005, 0.015
				env := min(1, float64(i)/(attackS*rate), float64(ns-i)/(releaseS*rate))
				thirdHarmonicAboveFundamental := 0.15*math.Sin(phase) + 0.1*math.Sin(2*phase) + 0.25*math.Sin(3*phase)
				v = env * thirdHarmonicAboveFundamental
			}
			s = append(s, v)
		}
	}
	// Step 2: Add the low chord and the two noise hits.
	seed := uint32(1)
	for i := range s {
		t := float64(i) / rate
		const c3Hz, g3Hz = 130.81, 196
		s[i] += 0.1*math.Sin(2*math.Pi*c3Hz*t) + 0.07*math.Sin(2*math.Pi*g3Hz*t)
		for _, at := range []float64{1.6, 1.9} {
			if d := t - at; d >= 0 && d < 0.02 {
				seed = seed*1664525 + 1013904223
				s[i] += 0.4 * math.Exp(-d/0.005) * (float64(seed>>8)/(1<<24)*2 - 1)
			}
		}
	}
	// Step 3: Write the WAV header and the samples.
	var b bytes.Buffer
	le := binary.LittleEndian
	b.WriteString("RIFF")
	binary.Write(&b, le, uint32(36+2*len(s)))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(2 * rate), uint16(2), uint16(16)} {
		binary.Write(&b, le, v)
	}
	b.WriteString("data")
	binary.Write(&b, le, uint32(2*len(s)))
	for _, v := range s {
		binary.Write(&b, le, int16(math.Round(max(-1, min(1, v))*32767)))
	}
	return b.Bytes()
}

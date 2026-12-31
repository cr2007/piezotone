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
	"strings"
)

// main writes song.mid and tune.wav to testdata/in, and the MP3, FLAC and
// Ogg Vorbis copies of tune.wav with ffmpeg.
func main() {
	if err := os.MkdirAll("testdata/in", 0o755); err != nil {
		log.Fatal(err)
	}
	write("testdata/in/song.mid", song())
	write("testdata/in/tune.wav", tune())
	args := strings.Fields(`-y -loglevel error -i testdata/in/tune.wav
		-map_metadata -1 -bitexact -c:a libmp3lame -b:a 64k testdata/in/tune.mp3
		-map_metadata -1 -bitexact -c:a flac testdata/in/tune.flac
		-map_metadata -1 -bitexact -ac 2 -c:a vorbis -strict -2 testdata/in/tune.ogg`)
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		log.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
}

// write writes b to the file name and stops the program on an error.
func write(name string, b []byte) {
	if err := os.WriteFile(name, b, 0o644); err != nil {
		log.Fatal(err)
	}
}

// song returns a MIDI file of four tracks: two tempos, chords with more
// notes than the tune, the tune, and drums with the most notes. The tune has
// no track name, and its notes use running status, also after a lyric meta
// event.
func song() []byte {
	// Step 1: Name the delta times at 480 ticks per quarter, and the keys.
	const now, eighth, quarter, half, longerThanOneBuzzerStep = "\x00", "\x81\x70", "\x83\x60", "\x87\x40", "\x8F\x00"
	const kick, c3, e3, g3, b4, c5, d5, e5, f5, g5 = "\x24", "\x30", "\x34", "\x37", "\x47", "\x48", "\x4A", "\x4C", "\x4D", "\x4F"
	const on, softOn, off, lyric = "\x64", "\x46", "\x00", "\xFF\x05\x01a"
	// Step 2: Write the events of each track.
	tempos := now + "\xFF\x51\x03\x09\x27\xC0" + "\xBC\x00" + "\xFF\x51\x03\x06\x8A\x1B"
	chordsWithMoreNotesThanTheTune := strings.Repeat(now+"\x91"+c3+softOn+now+e3+softOn+now+g3+softOn+
		half+"\x81"+c3+off+now+e3+off+now+g3+off, 16)
	restThenSameNoteTwice := quarter + e5 + on + quarter + e5 + off + now + e5 + on + quarter + e5 + off
	unnamedTuneWithRunningStatusAfterLyrics := strings.Repeat(now+"\x90"+c5+on+now+lyric+quarter+c5+off+
		now+"\x90"+d5+on+quarter+d5+off+
		now+e5+on+eighth+g5+on+eighth+g5+off+eighth+e5+off+
		restThenSameNoteTwice+
		now+f5+on+eighth+f5+off+now+d5+on+eighth+d5+off+
		now+c5+on+longerThanOneBuzzerStep+c5+off+now+b4+on+quarter+b4+off, 2)
	drumsWithTheMostNotes := strings.Repeat(now+"\x99"+kick+on+eighth+"\x89"+kick+off, 64)
	// Step 3: Write the header of format 1 with 4 tracks, then the tracks.
	file := []byte("MThd\x00\x00\x00\x06\x00\x01\x00\x04\x01\xE0")
	for _, events := range []string{tempos, chordsWithMoreNotesThanTheTune, unnamedTuneWithRunningStatusAfterLyrics, drumsWithTheMostNotes} {
		events += now + "\xFF\x2F\x00"
		file = binary.BigEndian.AppendUint32(append(file, "MTrk"...), uint32(len(events)))
		file = append(file, events...)
	}
	return file
}

// tune returns a 16 kHz mono 16-bit WAV of the melody with harmonics, over a
// quieter C3 and G3 and with two noise hits at 1.6 s and 1.9 s.
func tune() []byte {
	const rate, rest = 16000, -1
	melody := []struct{ midi, ms int }{{72, 300}, {74, 300}, {76, 300}, {76, 300}, {rest, 200}, {79, 900}, {77, 250}, {76, 250}, {74, 250}, {72, 750}}
	var pcm []int16
	phase, seed := 0.0, uint32(1)
	for _, n := range melody {
		ns := n.ms * rate / 1000
		for i := range ns {
			// Step 1: Play the melody with an attack and a release.
			v := 0.0
			if n.midi != rest {
				phase += 2 * math.Pi * 440 * math.Pow(2, float64(n.midi-69)/12) / rate
				const attackS, releaseS = 0.005, 0.015
				env := min(1, float64(i)/(attackS*rate), float64(ns-i)/(releaseS*rate))
				thirdHarmonicAboveFundamental := 0.15*math.Sin(phase) + 0.1*math.Sin(2*phase) + 0.25*math.Sin(3*phase)
				v = env * thirdHarmonicAboveFundamental
			}
			// Step 2: Add the low chord and the two noise hits.
			t := float64(len(pcm)) / rate
			const c3Hz, g3Hz = 130.81, 196
			v += 0.1*math.Sin(2*math.Pi*c3Hz*t) + 0.07*math.Sin(2*math.Pi*g3Hz*t)
			for _, at := range []float64{1.6, 1.9} {
				if d := t - at; d >= 0 && d < 0.02 {
					seed = seed*1664525 + 1013904223
					v += 0.4 * math.Exp(-d/0.005) * (float64(seed>>8)/(1<<24)*2 - 1)
				}
			}
			pcm = append(pcm, int16(math.Round(max(-1, min(1, v))*32767)))
		}
	}
	// Step 3: Write the WAV header and the samples.
	var b bytes.Buffer
	dataLen := uint32(2 * len(pcm))
	for _, v := range []any{
		[]byte("RIFF"), 36 + dataLen,
		[]byte("WAVEfmt "), uint32(16), uint16(1), uint16(1), uint32(rate), uint32(2 * rate), uint16(2), uint16(16),
		[]byte("data"), dataLen, pcm,
	} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	return b.Bytes()
}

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

func main() {
	if err := os.MkdirAll("testdata/in", 0o755); err != nil {
		log.Fatal(err)
	}
	write("testdata/in/song.mid", song())
	write("testdata/in/tune.wav", tune())
	for _, c := range [][]string{
		{"-c:a", "libmp3lame", "-b:a", "64k", "testdata/in/tune.mp3"},
		{"-c:a", "flac", "testdata/in/tune.flac"},
		{"-ac", "2", "-c:a", "vorbis", "-strict", "-2", "testdata/in/tune.ogg"}, // the built-in encoder needs 2 channels
	} {
		args := append([]string{"-y", "-loglevel", "error", "-i", "testdata/in/tune.wav", "-map_metadata", "-1", "-bitexact"}, c...)
		if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			log.Fatalf("ffmpeg %v: %v\n%s", c, err, out)
		}
	}
}

func write(name string, b []byte) {
	if err := os.WriteFile(name, b, 0o644); err != nil {
		log.Fatal(err)
	}
}

// song is a type 1 file at 480 ticks per quarter note:
//   - track 0: 100 BPM, then 140 BPM from tick 7680;
//   - track 1, channel 1: held chords, more notes than the tune;
//   - track 2, channel 0: the tune, with no name. It has a two-note chord, a rest,
//     a repeated note, a note longer than one buzzer step, and note offs that use
//     running status after a lyric event, as in karaoke files;
//   - track 3, channel 9: drums, the most notes.
func song() []byte {
	var tempo, pads, drums smf.Track
	tempo.Add(0, smf.MetaTempo(100))
	tempo.Add(7680, smf.MetaTempo(140))
	tempo.Close(0)
	for range 16 {
		for _, k := range []uint8{48, 52, 55} {
			pads.Add(0, midi.NoteOn(1, k, 70))
		}
		pads.Add(960, midi.NoteOff(1, 48))
		pads.Add(0, midi.NoteOff(1, 52))
		pads.Add(0, midi.NoteOff(1, 55))
	}
	pads.Close(0)
	for range 64 {
		drums.Add(0, midi.NoteOn(9, 36, 100))
		drums.Add(240, midi.NoteOff(9, 36))
	}
	drums.Close(0)
	s := smf.New()
	s.TimeFormat = smf.MetricTicks(480)
	for _, tr := range []smf.Track{tempo, pads} {
		if err := s.Add(tr); err != nil {
			log.Fatal(err)
		}
	}
	var b bytes.Buffer
	if _, err := s.WriteTo(&b); err != nil {
		log.Fatal(err)
	}
	head := b.Bytes()
	binary.BigEndian.PutUint16(head[10:], 4) // 4 tracks: the raw tune and the drums follow
	var dr bytes.Buffer
	d := smf.New()
	d.TimeFormat = smf.MetricTicks(480)
	if err := d.Add(drums); err != nil {
		log.Fatal(err)
	}
	if _, err := d.WriteTo(&dr); err != nil {
		log.Fatal(err)
	}
	return append(append(head, tuneTrack()...), dr.Bytes()[14:]...) // the drum track chunk without its header
}

// tuneTrack is the MTrk chunk of the tune, written byte by byte for the running status.
func tuneTrack() []byte {
	var t []byte
	ev := func(delta uint32, b ...byte) {
		var v []byte
		for v = []byte{byte(delta & 0x7F)}; delta > 0x7F; v = append([]byte{byte(delta&0x7F | 0x80)}, v...) {
			delta >>= 7
		}
		t = append(append(t, v...), b...)
	}
	for range 2 {
		ev(0, 0x90, 72, 100) // C5
		ev(0, 0xFF, 0x05, 1, 'a')
		ev(480, 72, 0) // note off by running status after the lyric
		ev(0, 0x90, 74, 100)
		ev(480, 74, 0)
		ev(0, 76, 100) // E5, and G5 over it for a quarter: the higher note sounds
		ev(240, 79, 100)
		ev(240, 79, 0)
		ev(240, 76, 0)
		ev(480, 76, 100) // after a rest: E5 twice
		ev(480, 76, 0)
		ev(0, 76, 100)
		ev(480, 76, 0)
		ev(0, 77, 100)
		ev(240, 77, 0)
		ev(0, 74, 100)
		ev(240, 74, 0)
		ev(0, 72, 100) // C5 for 4 quarters: 2.4 s, longer than one buzzer step
		ev(1920, 72, 0)
		ev(0, 71, 100)
		ev(480, 71, 0)
	}
	ev(0, 0xFF, 0x2F, 0)
	return append(binary.BigEndian.AppendUint32([]byte("MTrk"), uint32(len(t))), t...)
}

// tune is 3.8 s of 16-bit mono WAV at 16 kHz: a melody whose third harmonic is
// stronger than its fundamental, over a quieter held chord, as in a phone
// ringtone. It has a repeated note, a rest and two noise clicks in its long note.
func tune() []byte {
	const rate = 16000
	type tone struct {
		midi float64 // -1 is a rest
		ms   int
	}
	melody := []tone{{72, 300}, {74, 300}, {76, 300}, {76, 300}, {-1, 200}, {79, 900}, {77, 250}, {76, 250}, {74, 250}, {72, 750}}
	var s []float64
	phase := 0.0
	for _, n := range melody {
		ns := n.ms * rate / 1000
		for i := range ns {
			v := 0.0
			if n.midi >= 0 {
				phase += 2 * math.Pi * 440 * math.Pow(2, (n.midi-69)/12) / rate
				env := min(1, float64(i)/(0.005*rate), float64(ns-i)/(0.015*rate)) // attack 5 ms, release 15 ms
				v = env * (0.15*math.Sin(phase) + 0.1*math.Sin(2*phase) + 0.25*math.Sin(3*phase))
			}
			s = append(s, v)
		}
	}
	seed := uint32(1)
	for i := range s {
		t := float64(i) / rate
		s[i] += 0.1*math.Sin(2*math.Pi*130.81*t) + 0.07*math.Sin(2*math.Pi*196*t) // C3 and G3
		for _, at := range []float64{1.6, 1.9} {                                  // in the G5 from 1.4 s to 2.3 s
			if d := t - at; d >= 0 && d < 0.02 {
				seed = seed*1664525 + 1013904223
				s[i] += 0.4 * math.Exp(-d/0.005) * (float64(seed>>8)/(1<<24)*2 - 1)
			}
		}
	}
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

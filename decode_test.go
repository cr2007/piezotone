package piezotone

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	mp3 "github.com/tphakala/go-mp3"
)

func encodeMP3(t *testing.T, s []float32, rate int) []byte {
	t.Helper()
	e, err := mp3.NewEncoder(mp3.EncoderConfig{SampleRate: rate, Channels: 1})
	if err != nil {
		t.Fatal(err)
	}
	var out []byte
	for i := 0; i < len(s); i += mp3.FrameSize {
		if out, err = e.EncodeFrame(out, [][]float32{s[i:min(len(s), i+mp3.FrameSize)]}); err != nil {
			t.Fatal(err)
		}
	}
	if out, err = e.EncodeFrame(out, nil); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDecodeMP3(t *testing.T) {
	ref := refNotes(t)
	for _, rate := range []int{44100, 48000} {
		samples, got, err := Decode(encodeMP3(t, synth(ref, rate, true), rate))
		if err != nil || got != rate {
			t.Fatalf("Decode: %d Hz, %v", got, err)
		}
		checkTranscription(t, ref, samples, rate)
	}
}

func TestDecodeFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	ref := refNotes(t)
	dir := t.TempDir()
	wav := filepath.Join(dir, "in.wav")
	s := synth(ref, 44100, false)
	stereoForFLACDecorrelation := make([]float32, 0, 2*len(s))
	for _, v := range s {
		stereoForFLACDecorrelation = append(stereoForFLACDecorrelation, v, v)
	}
	if err := os.WriteFile(wav, writeWAV(stereoForFLACDecorrelation, 44100, 2, 24, waveFormatPCM, false), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, ext, codec string
		extra            []string
	}{
		{"flac", "flac", "flac", nil}, {"ogg", "ogg", "vorbis", nil}, {"mp3", "mp3", "libmp3lame", nil},
		{"mp3 with an ID3v1 tag after the last frame", "mp3", "libmp3lame", []string{"-write_id3v1", "1", "-metadata", "title=x"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := filepath.Join(dir, "out."+c.ext)
			args := append([]string{"-v", "error", "-y", "-i", wav, "-c:a", c.codec, "-strict", "-2"}, c.extra...)
			if b, err := exec.Command("ffmpeg", append(args, out)...).CombinedOutput(); err != nil {
				if strings.Contains(string(b), "Unknown encoder") {
					t.Skipf("ffmpeg: %s", b)
				}
				t.Fatalf("ffmpeg: %v: %s", err, b)
			}
			b, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			samples, rate, err := Decode(b)
			if err != nil || rate != 44100 {
				t.Fatalf("Decode: %d Hz, %v", rate, err)
			}
			checkTranscription(t, ref, samples, rate)
			if len(samples) != len(s) {
				t.Errorf("%d samples, want %d: the decoder must cut the encoder delay and padding", len(samples), len(s))
			}
		})
	}
}

func TestDecodeUnknown(t *testing.T) {
	if _, _, err := Decode([]byte("hello, world")); err == nil {
		t.Error("no error")
	}
}

func TestDecodeStopsAfter30Min(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	dir := t.TempDir()
	for _, c := range []struct{ ext, codec, layout, rate string }{
		{"flac", "flac", "mono", "1000"}, {"ogg", "vorbis", "stereo", "1000"}, {"mp3", "libmp3lame", "mono", "8000"},
	} {
		t.Run(c.ext, func(t *testing.T) {
			out := filepath.Join(dir, "silence."+c.ext)
			silence := "anullsrc=r=" + c.rate + ":cl=" + c.layout
			cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", silence, "-t", "1801", "-c:a", c.codec, "-strict", "-2", out)
			if b, err := cmd.CombinedOutput(); err != nil {
				if strings.Contains(string(b), "Unknown encoder") {
					t.Skipf("ffmpeg: %s", b)
				}
				t.Fatalf("ffmpeg: %v: %s", err, b)
			}
			b, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := Decode(b); !errors.Is(err, errTooLong) {
				t.Errorf("Decode of 30 min 1 s of silence: %v, want errTooLong", err)
			}
		})
	}
}

func TestDecodeMP3TagsDoNotChangeTheSamples(t *testing.T) {
	file := encodeMP3(t, synth(refNotes(t), 44100, true), 44100)
	want, _, err := Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	id3v1 := append([]byte("TAG"), make([]byte, 125)...)
	id3v2 := append([]byte("ID3\x04\x00\x00\x00\x00\x00\x0a"), make([]byte, 10)...)
	for name, b := range map[string][]byte{
		"ID3v1 tag at the end":   append(slices.Clone(file), id3v1...),
		"ID3v2 tag at the start": append(slices.Clone(id3v2), file...),
	} {
		got, _, err := Decode(b)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %d samples, %v; want the %d samples of the file without the tag", name, len(got), err, len(want))
		}
	}
}

func oggCRC(page []byte) uint32 {
	var c uint32
	for _, b := range page {
		c ^= uint32(b) << 24
		for range 8 {
			c = c<<1 ^ 0x04c11db7*(c>>31)
		}
	}
	return c
}

func patchOggPage(t *testing.T, b []byte, last bool, patch func(page []byte)) []byte {
	t.Helper()
	b = slices.Clone(b)
	at := 0
	if last {
		at = bytes.LastIndex(b, []byte("OggS"))
	}
	page := b[at:]
	size := 27 + int(page[26])
	for _, s := range page[27:size] {
		size += int(s)
	}
	page = page[:size]
	patch(page)
	binary.LittleEndian.PutUint32(page[22:], 0)
	binary.LittleEndian.PutUint32(page[22:], oggCRC(page))
	return b
}

func TestDecodeBadOggHeaderIsAnError(t *testing.T) {
	ogg, err := os.ReadFile("testdata/sine440-mono.ogg")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Decode(patchOggPage(t, ogg, false, func([]byte) {})); err != nil {
		t.Fatalf("the page patch breaks a good file: %v", err)
	}
	const vorbisHeader = 28 + 7
	for name, c := range map[string]struct {
		last  bool
		patch func(page []byte)
	}{
		"0 channels":                          {false, func(p []byte) { p[vorbisHeader+4] = 0 }},
		"sample rate 0":                       {false, func(p []byte) { binary.LittleEndian.PutUint32(p[vorbisHeader+5:], 0) }},
		"last granule before the last sample": {true, func(p []byte) { binary.LittleEndian.PutUint64(p[6:], 0) }},
	} {
		s, rate, err := func() (s []float32, rate int, err error) {
			defer func() {
				if p := recover(); p != nil {
					err = fmt.Errorf("panic: %v", p)
				}
			}()
			return Decode(patchOggPage(t, ogg, c.last, c.patch))
		}()
		if err == nil || strings.HasPrefix(err.Error(), "panic") || errors.Is(err, errTooLong) {
			t.Errorf("%s: %d samples at %d Hz, %v; want a decode error", name, len(s), rate, err)
		}
	}
}

func TestDecodeMP3WithTwoSampleRatesIsAnError(t *testing.T) {
	a, b := encodeMP3(t, synth(refNotes(t), 44100, true), 44100), encodeMP3(t, synth(refNotes(t), 48000, true), 48000)
	if s, rate, err := Decode(append(a, b...)); err == nil {
		t.Errorf("44.1 kHz then 48 kHz: %d samples at %d Hz, no error; want an error, not one rate for all samples", len(s), rate)
	}
}

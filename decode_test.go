package piezotone

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jfreymuth/oggvorbis"
	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"
	mp3 "github.com/tphakala/go-mp3"
)

// encodeMP3 returns s as an MP3 file at rate Hz from the go-mp3 encoder,
// with s on each of channels.
func encodeMP3(t *testing.T, s []float32, rate, channels int) []byte {
	t.Helper()
	e, err := mp3.NewEncoder(mp3.EncoderConfig{SampleRate: rate, Channels: channels})
	if err != nil {
		t.Fatal(err)
	}
	var out []byte
	for i := 0; i < len(s); i += mp3.FrameSize {
		sameOnEachChannel := slices.Repeat([][]float32{s[i:min(len(s), i+mp3.FrameSize)]}, channels)
		if out, err = e.EncodeFrame(out, sameOnEachChannel); err != nil {
			t.Fatal(err)
		}
	}
	if out, err = e.EncodeFrame(out, nil); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDecodeMP3KeepsTheRateAndTheNotes(t *testing.T) {
	ref := refNotes(t)
	for _, rate := range []int{44100, 48000} {
		samples, got, err := Decode(encodeMP3(t, synth(ref, rate, true), rate, 1))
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

func TestDecodeFindsTheFormatFromTheFirstBytes(t *testing.T) {
	for _, c := range []struct {
		name string
		b    []byte
		want string
	}{
		{"text", []byte("hello, world"), "unknown file format"},
		{"empty file", nil, "unknown file format"},
		{"RIFF WAVE header of 12 bytes is a WAV file", []byte("RIFF\x04\x00\x00\x00WAVE"), "no data chunk"},
	} {
		if _, _, err := Decode(c.b); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error with %q", c.name, err, c.want)
		}
	}
}

func FuzzDecode(f *testing.F) {
	tone := make([]float32, 4410)
	for i := range tone {
		tone[i] = float32(math.Sin(2 * math.Pi * 440 * float64(i) / 44100))
	}
	f.Add(writeWAV(tone, 44100, 1, 16, waveFormatPCM, false))
	f.Add(writeWAV(tone, 8000, 2, 24, waveFormatPCM, true))
	f.Add(writeWAV(tone, 22050, 1, 32, waveFormatFloat, false))
	f.Add(encodeMP3(&testing.T{}, tone, 44100, 1))
	f.Add([]byte("fLaC"))
	f.Add([]byte("OggS"))
	f.Fuzz(func(t *testing.T, b []byte) {
		s, rate, err := Decode(b)
		if err != nil {
			return
		}
		if rate <= 0 {
			t.Fatalf("rate %d with no error", rate)
		}
		const maxSamplesForAFastRun = 1 << 13
		if len(s) > maxSamplesForAFastRun {
			return
		}
		notes, err := FromPCM(s, rate, PCMOptions{Drums: len(b)%2 == 0, MinNoteMS: int(b[len(b)-1]) % 70})
		if err == nil {
			checkMelody(t, notes)
		}
	})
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

func TestTooLongAllowsExactly30Min(t *testing.T) {
	for _, rate := range []int{8000, 48000} {
		if n := 30 * 60 * rate; tooLong(n, rate) || !tooLong(n+1, rate) {
			t.Errorf("%d Hz: tooLong(%d) = %v, tooLong(%d) = %v; want 30 min to pass and one sample more to fail", rate, n, tooLong(n, rate), n+1, tooLong(n+1, rate))
		}
	}
}

func TestDecodeMP3TagsDoNotChangeTheSamples(t *testing.T) {
	file := encodeMP3(t, synth(refNotes(t), 44100, true), 44100, 1)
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

// xingFrame returns an MPEG-1 Layer III frame header with a Xing or Info
// tag id, its flags, a zero field for each flag that is set, and tail.
func xingFrame(id string, flags uint32, tail []byte) []byte {
	const mpeg1Layer3At44100, stereoSideInfo = "\xff\xfb\x90\x64", 32
	f := append([]byte(mpeg1Layer3At44100), make([]byte, stereoSideInfo)...)
	f = binary.BigEndian.AppendUint32(append(f, id...), flags)
	for bit, size := range []int{4, 4, 100, 4} {
		if flags&(1<<bit) != 0 {
			f = append(f, make([]byte, size)...)
		}
	}
	return append(f, tail...)
}

// lameExtension returns a LAME tag of encoder with the encoder delay and
// padding in samples, 12 bits each.
func lameExtension(encoder string, delay, padding int) []byte {
	b := append([]byte(encoder), make([]byte, 17)...)
	return append(b, byte(delay>>4), byte(delay<<4|padding>>8), byte(padding))
}

func TestLameTagReadsTheDelayAndPadding(t *testing.T) {
	const delay, padding, decoderDelay = 576, 1000, 529
	lame := lameExtension("LAME", delay, padding)
	for _, c := range []struct {
		name      string
		frame     []byte
		skip, pad int
		ok        bool
	}{
		{"audio frame with no Xing or Info tag", append([]byte("\xff\xfb\x90\x64"), make([]byte, 413)...), 0, 0, false},
		{"Xing ID cut inside the flags", xingFrame("Xing", 0, nil)[:42], 0, 0, false},
		{"Xing ID and flags with no fields is a tag frame", xingFrame("Xing", 0, nil), 0, 0, true},
		{"LAME tag right after the flags", xingFrame("Xing", 0, lame), delay + decoderDelay, padding - decoderDelay, true},
		{"Lavf tag", xingFrame("Info", 0, lameExtension("Lavf", delay, padding)), delay + decoderDelay, padding - decoderDelay, true},
		{"unknown encoder gives no delay", xingFrame("Xing", 0, lameExtension("GOGO", delay, padding)), 0, 0, true},
		{"LAME tag cut before the delay field", xingFrame("Xing", 0, lame[:10]), 0, 0, true},
	} {
		if skip, pad, ok := lameTag(c.frame); skip != c.skip || pad != c.pad || ok != c.ok {
			t.Errorf("%s: lameTag = %d, %d, %v; want %d, %d, %v", c.name, skip, pad, ok, c.skip, c.pad, c.ok)
		}
	}
}

func FuzzLameTag(f *testing.F) {
	const monoMPEG1TagOffset = 21
	tag := append(make([]byte, monoMPEG1TagOffset), "Info\x00\x00\x00\x0f"...)
	tag = append(append(tag, make([]byte, 112)...), "Lavc63.24\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x24\x04\xa4"...)
	f.Add(tag)
	f.Fuzz(func(t *testing.T, frame []byte) {
		if skip, pad, _ := lameTag(frame); skip < 0 || pad < 0 || skip > 4095+529 || pad > 4095 {
			t.Fatalf("skip %d, pad %d", skip, pad)
		}
	})
}

// encodeFLAC returns a FLAC file with the format of info. Each header gives
// one frame, and the frame holds the value of each channel in values.
func encodeFLAC(t *testing.T, info meta.StreamInfo, headers []frame.Header, values [][]int32) []byte {
	t.Helper()
	var b bytes.Buffer
	enc, err := flac.NewEncoder(&b, &info)
	if err != nil {
		t.Fatal(err)
	}
	for i, h := range headers {
		f := &frame.Frame{Header: h}
		for _, v := range values[i] {
			f.Subframes = append(f.Subframes, &frame.Subframe{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: slices.Repeat([]int32{v}, int(h.BlockSize)), NSamples: int(h.BlockSize)})
		}
		if err := enc.WriteFrame(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDecodeFLACScalesToFullScaleAndAveragesTheChannels(t *testing.T) {
	const rate, bits, n = 8000, 16, 16
	h := frame.Header{HasFixedBlockSize: true, BlockSize: n, SampleRate: rate, Channels: frame.ChannelsLR, BitsPerSample: bits}
	b := encodeFLAC(t, meta.StreamInfo{BlockSizeMin: n, BlockSizeMax: n, SampleRate: rate, NChannels: 2, BitsPerSample: bits, NSamples: n}, []frame.Header{h}, [][]int32{{-32768, 16384}})
	got, gotRate, err := Decode(b)
	if want := slices.Repeat([]float32{-0.25}, n); err != nil || gotRate != rate || !slices.Equal(got, want) {
		t.Errorf("Decode = %v, %d Hz, %v; want %v: -32768 is -1, 16384 is 0.5, and the mono sample is their mean", got, gotRate, err, want)
	}
}

func TestDecodeFLACAfterAnID3v2Tag(t *testing.T) {
	info := meta.StreamInfo{BlockSizeMin: 16, BlockSizeMax: 16, SampleRate: 8000, NChannels: 1, BitsPerSample: 16, NSamples: 16}
	h := frame.Header{HasFixedBlockSize: true, BlockSize: 16, SampleRate: 8000, Channels: frame.ChannelsMono, BitsPerSample: 16}
	b := encodeFLAC(t, info, []frame.Header{h}, [][]int32{{1 << 14}})
	const bodyLen, footerFlag = 300, 0x10
	body := make([]byte, bodyLen)
	for name, tag := range map[string][]byte{
		"a tag of 300 bytes": append([]byte{'I', 'D', '3', 3, 0, 0, 0, 0, bodyLen >> 7, bodyLen & 0x7F}, body...),
		"a tag with a footer": slices.Concat([]byte{'I', 'D', '3', 4, 0, footerFlag, 0, 0, bodyLen >> 7, bodyLen & 0x7F}, body,
			[]byte{'3', 'D', 'I', 4, 0, footerFlag, 0, 0, bodyLen >> 7, bodyLen & 0x7F}),
	} {
		if got, rate, err := Decode(append(tag, b...)); err != nil || len(got) != 16 || rate != 8000 {
			t.Errorf("%s: %d samples at %d Hz, %v; want the 16 samples at 8000 Hz of the FLAC file after the tag", name, len(got), rate, err)
		}
	}
	if _, _, err := Decode([]byte("ID3\x03\x00\x00\x7f\x7f\x7f\x7f")); err == nil {
		t.Error("a file with only a tag header that claims 256 MiB: no error")
	}
}

func TestDecodeFLACNamesTheBitDepthThatItCannotRead(t *testing.T) {
	for _, bits := range []uint8{4, 14, 32} {
		info := meta.StreamInfo{BlockSizeMin: 16, BlockSizeMax: 16, SampleRate: 8000, NChannels: 1, BitsPerSample: bits}
		_, _, err := Decode(encodeFLAC(t, info, nil, nil))
		if want := fmt.Sprintf("%d bits per sample are not supported; convert the file to 16 or 24 bits", bits); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%d bits: %v; want an error that contains %q", bits, err, want)
		}
	}
}

func TestDecodeFLACFollowsTheHeaderOfEachFrame(t *testing.T) {
	const rate, n = 8000, 16
	info := meta.StreamInfo{BlockSizeMin: n, BlockSizeMax: n, SampleRate: rate, NChannels: 1, BitsPerSample: 16, NSamples: 2 * n}
	first := frame.Header{HasFixedBlockSize: true, BlockSize: n, SampleRate: rate, Channels: frame.ChannelsMono, BitsPerSample: 16}
	t.Run("a change of the bits per sample keeps the scale", func(t *testing.T) {
		second := first
		second.BitsPerSample = 24
		got, _, err := Decode(encodeFLAC(t, info, []frame.Header{first, second}, [][]int32{{1 << 14}, {1 << 22}}))
		if want := slices.Repeat([]float32{0.5}, 2*n); err != nil || !slices.Equal(got, want) {
			t.Errorf("Decode = %v, %v; want %v: 2^14 of 16 bits and 2^22 of 24 bits are both half scale", got, err, want)
		}
	})
	t.Run("a change of the sample rate is an error", func(t *testing.T) {
		second := first
		second.SampleRate = 2 * rate
		got, gotRate, err := Decode(encodeFLAC(t, info, []frame.Header{first, second}, [][]int32{{1}, {1}}))
		if err == nil || !strings.Contains(err.Error(), "the sample rate changes from 8000 Hz to 16000 Hz") {
			t.Errorf("Decode = %d samples at %d Hz, %v; want an error with both rates", len(got), gotRate, err)
		}
	})
	t.Run("a frame with no rate has the rate of the stream", func(t *testing.T) {
		second := first
		second.SampleRate = 0
		if got, gotRate, err := Decode(encodeFLAC(t, info, []frame.Header{first, second}, [][]int32{{1}, {1}})); err != nil || len(got) != 2*n || gotRate != rate {
			t.Errorf("Decode = %d samples at %d Hz, %v; want %d samples at %d Hz", len(got), gotRate, err, 2*n, rate)
		}
	})
}

// oggCRC returns the CRC-32 of an Ogg page: polynomial 0x04c11db7, no
// reflection, start value 0 (RFC 3533, section 6).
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

// patchOggPage returns a copy of the Ogg file b with the first page, or the
// last page when last is true, changed by patch and given a new CRC.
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
		if err == nil || !strings.HasPrefix(err.Error(), "piezotone: Ogg Vorbis: ") || errors.Is(err, errTooLong) {
			t.Errorf("%s: %d samples at %d Hz, %v; want a decode error that names the format", name, len(s), rate, err)
		}
	}
}

func TestDecodeNamesOggOpus(t *testing.T) {
	ogg, err := os.ReadFile("testdata/sine440-mono.ogg")
	if err != nil {
		t.Fatal(err)
	}
	opus := patchOggPage(t, ogg, false, func(p []byte) { copy(p[28:], "OpusHead") })
	if _, _, err := Decode(opus); err == nil || !strings.Contains(err.Error(), "Ogg Opus") {
		t.Errorf("Decode of an Ogg page with OpusHead: %v; want an error that names Ogg Opus, not a bad header", err)
	}
}

func TestOggvorbisStillPanicsSoATestReachesTheDecodeRecover(t *testing.T) {
	ogg, err := os.ReadFile("testdata/sine440-mono.ogg")
	if err != nil {
		t.Fatal(err)
	}
	const vorbisHeader = 28 + 7
	for name, b := range map[string][]byte{
		"0 channels":                          patchOggPage(t, ogg, false, func(p []byte) { p[vorbisHeader+4] = 0 }),
		"last granule before the last sample": patchOggPage(t, ogg, true, func(p []byte) { binary.LittleEndian.PutUint64(p[6:], 0) }),
	} {
		panicked := func() (p any) {
			defer func() { p = recover() }()
			r, err := oggvorbis.NewReader(bytes.NewReader(b))
			if err != nil {
				return nil
			}
			buf := make([]float32, 4096*r.Channels())
			for n := 1; n > 0 && err == nil; n, err = r.Read(buf) {
			}
			return nil
		}()
		if panicked == nil {
			t.Errorf("%s: oggvorbis no longer panics on this input, so no test reaches the recover in Decode; add a test seam for it (issue #31)", name)
		}
	}
}

func TestDecodeOggWith65ChannelsKeepsAllSamples(t *testing.T) {
	ogg, err := os.ReadFile("testdata/sine440-mono.ogg")
	if err != nil {
		t.Fatal(err)
	}
	mono, _, err := Decode(ogg)
	if err != nil {
		t.Fatal(err)
	}
	const vorbisHeader, channels = 28 + 7, 65
	s, _, err := Decode(patchOggPage(t, ogg, false, func(p []byte) { p[vorbisHeader+4] = channels }))
	if err != nil || len(s) != len(mono) {
		t.Errorf("%d channels: %d samples, %v; want %d samples: Vorbis allows 255 channels, so one read must hold a frame of each", channels, len(s), err, len(mono))
	}
}

func TestDecodeOggWithMoreThan8ChannelsHasAShorterLimit(t *testing.T) {
	ogg, err := os.ReadFile("testdata/sine440-mono.ogg")
	if err != nil {
		t.Fatal(err)
	}
	const vorbisHeader, rate = 28 + 7, 100
	for channels, want := range map[byte]error{1: nil, 8: nil, 255: errTooManyChannels} {
		b := patchOggPage(t, ogg, false, func(p []byte) {
			p[vorbisHeader+4] = channels
			binary.LittleEndian.PutUint32(p[vorbisHeader+5:], rate)
		})
		if s, _, err := Decode(b); !errors.Is(err, want) {
			t.Errorf("%d channels: %d samples at %d Hz, %v; want %v: each channel costs as much as a mono file", channels, len(s), rate, err, want)
		}
	}
}

func TestDecodeMP3WithTwoSampleRatesIsAnError(t *testing.T) {
	a, b := encodeMP3(t, synth(refNotes(t), 44100, true), 44100, 1), encodeMP3(t, synth(refNotes(t), 48000, true), 48000, 1)
	if s, rate, err := Decode(append(a, b...)); err == nil {
		t.Errorf("44.1 kHz then 48 kHz: %d samples at %d Hz, no error; want an error, not one rate for all samples", len(s), rate)
	}
}

// TestDecodeMP3MixedBlockAt8kHzDecodes checks that Decode reads MPEG-2.5 8 kHz
// mono frames with a mixed short block. In go-mp3 v0.4.0, l3Reorder indexed
// past its slice on them (tphakala/go-mp3#121, fixed in v0.5.0).
func TestDecodeMP3MixedBlockAt8kHzDecodes(t *testing.T) {
	frame := make([]byte, 576)
	copy(frame, []byte{0xFF, 0xE3, 0x88, 0xC0, 0x00, 0x00, 0x00, 0x03, 0x48, 0x01, 0xA0, 0x00, 0x00})
	const frames, samplesPerMPEG2Frame = 4, 576
	s, rate, err := Decode(bytes.Repeat(frame, frames))
	if err != nil || rate != 8000 || len(s) != frames*samplesPerMPEG2Frame {
		t.Fatalf("%d samples at %d Hz, %v; want %d samples at 8000 Hz: go-mp3 before v0.5.0 panics on this frame", len(s), rate, err, frames*samplesPerMPEG2Frame)
	}
}

func TestDecodeStereoMP3AllocatesNoSlicePerFrame(t *testing.T) {
	const rate = 44100
	s := synth(refNotes(t), rate, true)
	allocs := map[int]float64{}
	for _, channels := range []int{1, 2} {
		b := encodeMP3(t, s, rate, channels)
		allocs[channels] = testing.AllocsPerRun(3, func() {
			if _, _, err := Decode(b); err != nil {
				t.Fatal(err)
			}
		})
	}
	if allocs[2] > 3*allocs[1] {
		t.Errorf("Decode made %v allocations for stereo and %v for mono; want at most 3 times as many: stereo frames go straight to the mono output", allocs[2], allocs[1])
	}
}

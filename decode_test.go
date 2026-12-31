package piezotone

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

// readFile returns the bytes of the file name.
func readFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ffmpeg runs ffmpeg with args and returns the file with the extension ext
// that it writes. It skips t when ffmpeg or the encoder is not installed.
func ffmpeg(t *testing.T, ext string, args ...string) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	out := filepath.Join(t.TempDir(), "out."+ext)
	args = slices.Concat([]string{"-v", "error"}, args, []string{"-strict", "-2", out})
	if b, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		if strings.Contains(string(b), "Unknown encoder") {
			t.Skipf("ffmpeg: %s", b)
		}
		t.Fatalf("ffmpeg: %v: %s", err, b)
	}
	return readFile(t, out)
}

func TestDecodeMP3KeepsTheRateAndTheNotes(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	ref := refNotes(t)
	wav := filepath.Join(t.TempDir(), "in.wav")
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
			t.Parallel()
			samples, rate, err := Decode(ffmpeg(t, c.ext, append([]string{"-i", wav, "-c:a", c.codec}, c.extra...)...))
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

func TestDecodeErrorSaysWhatIsWrong(t *testing.T) {
	mp3At := func(rate int) []byte { return encodeMP3(t, synth(refNotes(t), rate, true), rate, 1) }
	flacBlock := func(rate uint32) flacFrame { return flacFrame{16, rate, []int32{1}} }
	for _, c := range []struct {
		name string
		file []byte
		want string
	}{
		{"text", []byte("hello, world"), "unknown file format"},
		{"empty file", nil, "unknown file format"},
		{"RIFF WAVE header of 12 bytes is a WAV file", []byte("RIFF\x04\x00\x00\x00WAVE"), "WAV file has no data chunk"},
		{"only an ID3v2 header that claims 256 MiB", []byte("ID3\x03\x00\x00\x7f\x7f\x7f\x7f"), "MP3: no Layer III frames"},
		{"MP3 at 44.1 kHz and then 48 kHz has no one rate", append(mp3At(44100), mp3At(48000)...), "MP3: the sample rate changes from 44100 Hz to 48000 Hz"},
		{"FLAC with a frame at another rate", encodeFLAC(t, 16, 1, flacBlock(8000), flacBlock(16000)), "FLAC: the sample rate changes from 8000 Hz to 16000 Hz"},
		{"FLAC of 4 bits", encodeFLAC(t, 4, 1), "FLAC: 4 bits per sample are not supported; convert the file to 16 or 24 bits"},
		{"FLAC of 14 bits", encodeFLAC(t, 14, 1), "FLAC: 14 bits per sample are not supported; convert the file to 16 or 24 bits"},
		{"FLAC of 32 bits", encodeFLAC(t, 32, 1), "FLAC: 32 bits per sample are not supported; convert the file to 16 or 24 bits"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, rate, err := Decode(c.file)
			if !strings.HasPrefix(fmt.Sprint(err), "piezotone: "+c.want) || errors.Is(err, errTooLong) {
				t.Errorf("%d samples at %d Hz, %v; want an error that starts with %q", len(s), rate, err, "piezotone: "+c.want)
			}
		})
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
	f.Add(smallMP3(88))
	f.Add([]byte("fLaC"))
	f.Add([]byte("OggS"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if got, want := decodeOn(8, b), decodeOn(1, b); got != want {
			t.Fatalf("8 CPUs give %s; 1 CPU gives %s", got, want)
		}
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
	t.Parallel()
	for _, c := range []struct {
		ext, codec, layout, rate, seconds string
		copies                            int
	}{
		{"flac", "flac", "mono", "1000", "1801", 1}, {"ogg", "vorbis", "stereo", "1000", "1801", 1}, {"mp3", "libmp3lame", "mono", "8000", "60.04", 30},
	} {
		t.Run(c.ext, func(t *testing.T) {
			t.Parallel()
			silence := ffmpeg(t, c.ext, "-f", "lavfi", "-i", "anullsrc=r="+c.rate+":cl="+c.layout, "-t", c.seconds, "-c:a", c.codec)
			if _, _, err := Decode(bytes.Repeat(silence, c.copies)); !errors.Is(err, errTooLong) {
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
	for name, b := range map[string][]byte{
		"ID3v1 tag at the end":   slices.Concat(file, zeroPadded("TAG", 128)),
		"ID3v2 tag at the start": slices.Concat(zeroPadded("ID3\x04\x00\x00\x00\x00\x00\x0a", 20), file),
	} {
		got, _, err := Decode(b)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %d samples, %v; want the %d samples of the file without the tag", name, len(got), err, len(want))
		}
	}
}

// zeroPadded returns start and then zeros up to size bytes.
func zeroPadded(start string, size int) []byte {
	return append([]byte(start), make([]byte, size-len(start))...)
}

// xingFrame returns an MPEG-1 Layer III stereo frame header with a Xing or
// Info tag id that has no optional fields, then tail.
func xingFrame(id string, tail []byte) []byte {
	const headerAndSideInfo, noFields = 4 + 32, "\x00\x00\x00\x00"
	return slices.Concat(zeroPadded("\xff\xfb\x90\x64", headerAndSideInfo), []byte(id+noFields), tail)
}

// lameExtension returns a LAME tag of encoder with the encoder delay and
// padding in samples, 12 bits each.
func lameExtension(encoder string, delay, padding int) []byte {
	return append(zeroPadded(encoder, 21), byte(delay>>4), byte(delay<<4|padding>>8), byte(padding))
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
		{"audio frame with no Xing or Info tag", zeroPadded("\xff\xfb\x90\x64", 417), 0, 0, false},
		{"Xing ID cut inside the flags", xingFrame("Xing", nil)[:42], 0, 0, false},
		{"Xing ID and flags with no fields is a tag frame", xingFrame("Xing", nil), 0, 0, true},
		{"LAME tag right after the flags", xingFrame("Xing", lame), delay + decoderDelay, padding - decoderDelay, true},
		{"Lavf tag", xingFrame("Info", lameExtension("Lavf", delay, padding)), delay + decoderDelay, padding - decoderDelay, true},
		{"unknown encoder gives no delay", xingFrame("Xing", lameExtension("GOGO", delay, padding)), 0, 0, true},
		{"LAME tag cut before the delay field", xingFrame("Xing", lame[:10]), 0, 0, true},
	} {
		if skip, pad, ok := lameTag(c.frame); skip != c.skip || pad != c.pad || ok != c.ok {
			t.Errorf("%s: lameTag = %d, %d, %v; want %d, %d, %v", c.name, skip, pad, ok, c.skip, c.pad, c.ok)
		}
	}
}

func FuzzLameTag(f *testing.F) {
	const monoMPEG1TagOffset, allFields = 21, 4 + 4 + 100 + 4
	f.Add(slices.Concat(make([]byte, monoMPEG1TagOffset), zeroPadded("Info\x00\x00\x00\x0f", 8+allFields), lameExtension("Lavc63.24", 576, 1188)))
	f.Fuzz(func(t *testing.T, frame []byte) {
		if skip, pad, _ := lameTag(frame); skip < 0 || pad < 0 || skip > 4095+529 || pad > 4095 {
			t.Fatalf("skip %d, pad %d", skip, pad)
		}
	})
}

// flacFrame is a FLAC frame of 16 samples per channel. Each sample of channel
// c is values[c].
type flacFrame struct {
	bits   uint8
	rate   uint32
	values []int32
}

// encodeFLAC returns a FLAC file of frames. Its stream header gives 8000 Hz,
// bits per sample and channels.
func encodeFLAC(t *testing.T, bits uint8, channels int, frames ...flacFrame) []byte {
	t.Helper()
	const n = 16
	var b bytes.Buffer
	enc, err := flac.NewEncoder(&b, &meta.StreamInfo{BlockSizeMin: n, BlockSizeMax: n, SampleRate: 8000, NChannels: uint8(channels), BitsPerSample: bits, NSamples: uint64(n * len(frames))})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range frames {
		out := &frame.Frame{Header: frame.Header{HasFixedBlockSize: true, BlockSize: n, SampleRate: f.rate, Channels: frame.Channels(channels - 1), BitsPerSample: f.bits}}
		for _, v := range f.values {
			out.Subframes = append(out.Subframes, &frame.Subframe{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: slices.Repeat([]int32{v}, n), NSamples: n})
		}
		if err := enc.WriteFrame(out); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDecodeFLACGivesTheMonoSamplesOfEachFrame(t *testing.T) {
	half := flacFrame{16, 8000, []int32{1 << 14}}
	const size300, footerFlag = "\x00\x00\x02\x2c", "\x10"
	id3 := zeroPadded("ID3\x03\x00\x00"+size300, 10+300)
	id3WithFooter := append(zeroPadded("ID3\x04\x00"+footerFlag+size300, 10+300), "3DI\x04\x00"+footerFlag+size300...)
	for _, c := range []struct {
		name   string
		file   []byte
		frames int
		sample float32
	}{
		{"-32768 is -1, 16384 is 0.5, and the mono sample is their mean", encodeFLAC(t, 16, 2, flacFrame{16, 8000, []int32{-32768, 16384}}), 1, -0.25},
		{"2^14 of 16 bits and 2^22 of 24 bits are both half scale", encodeFLAC(t, 16, 1, half, flacFrame{24, 8000, []int32{1 << 22}}), 2, 0.5},
		{"a frame with no rate has the rate of the stream", encodeFLAC(t, 16, 1, flacFrame{16, 8000, []int32{1}}, flacFrame{16, 0, []int32{1}}), 2, 1.0 / 32768},
		{"a file after an ID3v2 tag of 300 bytes", append(id3, encodeFLAC(t, 16, 1, half)...), 1, 0.5},
		{"a file after an ID3v2 tag with a footer", append(id3WithFooter, encodeFLAC(t, 16, 1, half)...), 1, 0.5},
	} {
		got, rate, err := Decode(c.file)
		if want := slices.Repeat([]float32{c.sample}, 16*c.frames); err != nil || rate != 8000 || !slices.Equal(got, want) {
			t.Errorf("%s: Decode = %v, %d Hz, %v; want %v at 8000 Hz", c.name, got, rate, err, want)
		}
	}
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
	ogg := readFile(t, "testdata/sine440-mono.ogg")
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

func TestDecodeOggWithAFalseLengthKeepsTheMemoryLimit(t *testing.T) {
	const falseLength = 1 << 29
	s, rate, err := Decode(patchOggPage(t, readFile(t, "testdata/sine440-mono.ogg"), true, func(p []byte) { binary.LittleEndian.PutUint64(p[6:], falseLength) }))
	if err != nil || len(s) == 0 || cap(s) > maxSamples(rate)+1 {
		t.Errorf("Decode = %d samples with room for %d at %d Hz, %v; want room for %d or less", len(s), cap(s), rate, err, maxSamples(rate)+1)
	}
}

func TestDecodeNamesOggOpus(t *testing.T) {
	ogg := readFile(t, "testdata/sine440-mono.ogg")
	opus := patchOggPage(t, ogg, false, func(p []byte) { copy(p[28:], "OpusHead") })
	if _, _, err := Decode(opus); err == nil || !strings.Contains(err.Error(), "Ogg Opus") {
		t.Errorf("Decode of an Ogg page with OpusHead: %v; want an error that names Ogg Opus, not a bad header", err)
	}
}

func TestOggvorbisStillPanicsSoATestReachesTheDecodeRecover(t *testing.T) {
	ogg := readFile(t, "testdata/sine440-mono.ogg")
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
	ogg := readFile(t, "testdata/sine440-mono.ogg")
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
	ogg := readFile(t, "testdata/sine440-mono.ogg")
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

// TestDecodeMP3MixedBlockAt8kHzDecodes checks that Decode reads MPEG-2.5 8 kHz
// mono frames with a mixed short block. In go-mp3 v0.4.0, l3Reorder indexed
// past its slice on them (tphakala/go-mp3#121, fixed in v0.5.0).
func TestDecodeMP3MixedBlockAt8kHzDecodes(t *testing.T) {
	const frames, samplesPerMPEG2Frame = 4, 576
	frame := zeroPadded("\xFF\xE3\x88\xC0\x00\x00\x00\x03\x48\x01\xA0", 576)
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

// decodeOn returns the result of [Decode] with cpus CPUs as text. With 1 CPU,
// one decoder decodes all frames of an MP3 file.
func decodeOn(cpus int, b []byte) string {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(cpus))
	s, rate, err := Decode(b)
	return fmt.Sprintf("%d samples, %d Hz, %v, SHA-256 %x", len(s), rate, err, sha256.Sum256(sampleBytes(s)))
}

// smallMP3 returns frames with 11 bytes of main data that starts begin bytes
// before the frame. A decoder that starts 10 frames before a block has 88
// bytes at the last frame but one before the block, 99 at the last, then 110.
func smallMP3(begin int) (b []byte) {
	for i := range 200 {
		f := zeroPadded("\xFF\xF3\x14\xC0", 24)
		f[4] = byte(min(11*i, begin))
		if reservoirIsFull := i > 20; reservoirIsFull {
			copy(f[5:], "\x02\xC0\x53\x20\x00\x08\x42\xFC\x5A\x33\x99\x0F\x71\xE4\x2B\xD8\x66\x17")
			f[23] = byte(37 * i)
		}
		b = append(b, f...)
	}
	return b
}

func TestDecodeMP3InBlocksGivesTheSamplesOfOneDecoder(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(0))
	s := synth(refNotes(t), 44100, true)
	stereo, mono := encodeMP3(t, s, 44100, 2), encodeMP3(t, s, 44100, 1)
	middle := len(stereo)/2 + bytes.Index(stereo[len(stereo)/2:], stereo[:3])
	with := func(offset int, v byte) []byte {
		b := slices.Clone(stereo)
		b[middle+offset] = v
		return b
	}
	quiet := func(header string, size, frames int) []byte {
		return bytes.Repeat(zeroPadded(header, size), frames)
	}
	for _, c := range []struct {
		name     string
		b        []byte
		inBlocks bool
	}{
		{"stereo", stereo, true},
		{"mono", mono, true},
		{"junk after the frames", slices.Concat(stereo, make([]byte, 999)), true},
		{"CRC that looks like private bits", quiet("\xFF\xFA\x90\x00\x70\x70", 417, 130), true},
		{"main data in the warm-up", smallMP3(88), true},
		{"1 good frame before a block", smallMP3(99), false},
		{"no good frame before a block", smallMP3(110), false},
		{"private bits that copy old scale factors", with(5, 0x70), false},
		{"intensity stereo", with(3, 0x50), false},
		{"bad side information", with(8, 0xFF), false},
		{"main data that an earlier frame used", with(4, 0xFF), false},
		{"junk between two frames", slices.Insert(quiet("\xFF\xFB\x90\x00", 417, 130), 417*70, 0, 0, 0, 0), false},
		{"mono after stereo", slices.Concat(stereo, mono), false},
		{"8 kHz", quiet("\xFF\xE3\x88\xC0", 576, 130), false},
		{"free format with frames of 5 bytes", quiet("\xFF\xFA\x00\x00", 5, 130), false},
		{"no frames", []byte("\xFF\xFBtext"), false},
	} {
		if got, want := decodeOn(8, c.b), decodeOn(1, c.b); got != want {
			t.Errorf("%s: 8 CPUs give %s; 1 CPU gives %s", c.name, got, want)
		}
		for cpus, want := range map[int]bool{1: false, 8: c.inBlocks} {
			runtime.GOMAXPROCS(cpus)
			if got := len(decodePlainMP3(c.b)) > 0; got != want {
				t.Errorf("%s: with %d CPUs, decoded in blocks: %v, want %v", c.name, cpus, got, want)
			}
		}
	}
	runtime.GOMAXPROCS(8)
	const framesIn30Min = 30 * 60 * 24000 / 576
	if len(decodePlainMP3(quiet("\xFF\xF3\x14\xC0", 24, framesIn30Min+1))) > 0 {
		t.Error("decodePlainMP3 decodes more than 30 min; want the loop, which gives errTooLong")
	}
}

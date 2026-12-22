package piezotone

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"
)

func TestTooLongAllowsExactly30Min(t *testing.T) {
	for _, rate := range []int{8000, 48000} {
		if n := 30 * 60 * rate; tooLong(n, rate) || !tooLong(n+1, rate) {
			t.Errorf("%d Hz: tooLong(%d) = %v, tooLong(%d) = %v; want 30 min to pass and one sample more to fail", rate, n, tooLong(n, rate), n+1, tooLong(n+1, rate))
		}
	}
}

func TestDecodeShortFile(t *testing.T) {
	for _, c := range []struct {
		name string
		b    []byte
		want string
	}{
		{"empty file", nil, "unknown file format"},
		{"RIFF WAVE header of 12 bytes is a WAV file", []byte("RIFF\x04\x00\x00\x00WAVE"), "no data chunk"},
	} {
		if _, _, err := Decode(c.b); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error with %q", c.name, err, c.want)
		}
	}
}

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

func lameExtension(encoder string, delay, padding int) []byte {
	b := append([]byte(encoder), make([]byte, 17)...)
	return append(b, byte(delay>>4), byte(delay<<4|padding>>8), byte(padding))
}

func TestLameTag(t *testing.T) {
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

func TestDecodeFLACScalesToFullScaleAndAveragesTheChannels(t *testing.T) {
	const rate, bits, n = 8000, 16, 16
	var b bytes.Buffer
	enc, err := flac.NewEncoder(&b, &meta.StreamInfo{BlockSizeMin: n, BlockSizeMax: n, SampleRate: rate, NChannels: 2, BitsPerSample: bits, NSamples: n})
	if err != nil {
		t.Fatal(err)
	}
	left, right := slices.Repeat([]int32{-32768}, n), slices.Repeat([]int32{16384}, n)
	f := &frame.Frame{
		Header: frame.Header{HasFixedBlockSize: true, BlockSize: n, SampleRate: rate, Channels: frame.ChannelsLR, BitsPerSample: bits},
		Subframes: []*frame.Subframe{
			{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: left, NSamples: n},
			{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: right, NSamples: n},
		},
	}
	if err := enc.WriteFrame(f); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	got, gotRate, err := Decode(b.Bytes())
	if want := slices.Repeat([]float32{-0.25}, n); err != nil || gotRate != rate || !slices.Equal(got, want) {
		t.Errorf("Decode = %v, %d Hz, %v; want %v: -32768 is -1, 16384 is 0.5, and the mono sample is their mean", got, gotRate, err, want)
	}
}

func TestDecodeOggWith65Channels(t *testing.T) {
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

func wavChunk(id string, body []byte) []byte {
	c := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(body)))
	c = append(c, body...)
	if len(body)%2 == 1 {
		c = append(c, 0)
	}
	return c
}

func wavFmt(format, channels, rate, bits int, extra ...byte) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(format))
	b = binary.LittleEndian.AppendUint16(b, uint16(channels))
	b = binary.LittleEndian.AppendUint32(b, uint32(rate))
	b = binary.LittleEndian.AppendUint32(b, uint32(rate*channels*bits/8))
	b = binary.LittleEndian.AppendUint16(b, uint16(channels*bits/8))
	b = binary.LittleEndian.AppendUint16(b, uint16(bits))
	return append(b, extra...)
}

func riffFile(magic, form string, fmtBody, data []byte) []byte {
	return slices.Concat([]byte(magic), []byte{0, 0, 0, 0}, []byte(form), wavChunk("fmt ", fmtBody), data)
}

func TestReadWAVHeaders(t *testing.T) {
	pcm16 := wavChunk("data", []byte{0x00, 0x40, 0x00, 0x80})
	halfAndMinusOne := []float32{0.5, -1}
	float64Data := wavChunk("data", binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(nil, math.Float64bits(0.25)), math.Float64bits(-0.5)))
	const cbSize, validBits, noChannelMask, subformatPCM = "\x16\x00", "\x10\x00", "\x00\x00\x00\x00", "\x01\x00"
	for _, c := range []struct {
		name string
		file []byte
		want []float32
	}{
		{"RIFX is not RIFF", riffFile("RIFX", "WAVE", wavFmt(waveFormatPCM, 1, 8000, 16), pcm16), nil},
		{"AVI is not WAVE", riffFile("RIFF", "AVI ", wavFmt(waveFormatPCM, 1, 8000, 16), pcm16), nil},
		{"fmt chunk of 8 bytes", riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, 8000, 16)[:8], pcm16), nil},
		{"fmt chunk of 17 bytes has a pad byte", riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, 8000, 16, 0), pcm16), halfAndMinusOne},
		{"extensible fmt chunk with no subformat", riffFile("RIFF", "WAVE", wavFmt(waveFormatExtensible, 1, 8000, 16, 0, 0), pcm16), nil},
		{"extensible fmt chunk that ends after the subformat tag", riffFile("RIFF", "WAVE", wavFmt(waveFormatExtensible, 1, 8000, 16, []byte(cbSize+validBits+noChannelMask+subformatPCM)...), pcm16), halfAndMinusOne},
		{"sample rate 0", riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, 0, 16), pcm16), nil},
		{"12-bit PCM", riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, 8000, 12), pcm16), nil},
		{"64-bit float", riffFile("RIFF", "WAVE", wavFmt(waveFormatFloat, 1, 8000, 64), float64Data), []float32{0.25, -0.5}},
	} {
		got, _, err := ReadWAV(bytes.NewReader(c.file))
		if c.want == nil && err == nil || c.want != nil && (err != nil || !slices.Equal(got, c.want)) {
			t.Errorf("%s: %v, %v; want %v (nil: an error)", c.name, got, err, c.want)
		}
	}
}

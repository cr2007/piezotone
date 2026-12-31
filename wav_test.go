package piezotone

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

// writeWAV returns samples as a WAV file of format and bits, rounded to the
// integer scale. A JUNK chunk of odd size comes before the data chunk. With
// extensible, the fmt chunk is WAVE_FORMAT_EXTENSIBLE with format as the
// subformat.
func writeWAV(samples []float32, rate, channels, bits, format int, extensible bool) []byte {
	var data []byte
	for _, s := range samples {
		v := float64(s)
		switch {
		case format == waveFormatFloat:
			data = binary.LittleEndian.AppendUint32(data, math.Float32bits(s))
		case bits == 8:
			data = append(data, byte(int(math.Round(v*127))+128))
		case bits == 16:
			data = binary.LittleEndian.AppendUint16(data, uint16(int16(math.Round(v*32767))))
		case bits == 24:
			x := int32(math.Round(v * 8388607))
			data = append(data, byte(x), byte(x>>8), byte(x>>16))
		case bits == 32:
			data = binary.LittleEndian.AppendUint32(data, uint32(int32(math.Round(v*2147483647))))
		}
	}
	fmtBody := wavFmt(format, channels, rate, bits)
	if extensible {
		fmtBody = wavFmt(waveFormatExtensible, channels, rate, bits, extensibleTail(bits, format)...)
	}
	oddChunkWithPadByte := wavChunk("JUNK", []byte{1, 2, 3})
	return riffFile("RIFF", "WAVE", fmtBody, slices.Concat(oddChunkWithPadByte, wavChunk("data", data)))
}

// wavChunk returns a RIFF chunk of id with body, and a pad byte after an odd
// body.
func wavChunk(id string, body []byte) []byte {
	c := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(body)))
	c = append(c, body...)
	if len(body)%2 == 1 {
		c = append(c, 0)
	}
	return c
}

// wavFmt returns the body of a fmt chunk, then extra.
func wavFmt(format, channels, rate, bits int, extra ...byte) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(format))
	b = binary.LittleEndian.AppendUint16(b, uint16(channels))
	b = binary.LittleEndian.AppendUint32(b, uint32(rate))
	b = binary.LittleEndian.AppendUint32(b, uint32(rate*channels*bits/8))
	b = binary.LittleEndian.AppendUint16(b, uint16(channels*bits/8))
	b = binary.LittleEndian.AppendUint16(b, uint16(bits))
	return append(b, extra...)
}

// extensibleTail returns the WAVE_FORMAT_EXTENSIBLE part of a fmt chunk: the
// extension size, validBits, no channel mask and a subformat GUID that starts
// with subformat.
func extensibleTail(validBits, subformat int) []byte {
	const cbSize, noChannelMask = "\x16\x00", "\x00\x00\x00\x00"
	b := binary.LittleEndian.AppendUint16([]byte(cbSize), uint16(validBits))
	b = binary.LittleEndian.AppendUint16(append(b, noChannelMask...), uint16(subformat))
	restOfSubformatGUID := make([]byte, 14)
	return append(b, restOfSubformatGUID...)
}

// riffFile returns a RIFF file of form with the fmt chunk fmtBody, then data.
func riffFile(magic, form string, fmtBody, data []byte) []byte {
	fmtChunk := wavChunk("fmt ", fmtBody)
	size := binary.LittleEndian.AppendUint32(nil, uint32(len(form)+len(fmtChunk)+len(data)))
	return slices.Concat([]byte(magic), size, []byte(form), fmtChunk, data)
}

func TestReadWAVMixesEachBitDepthToMono(t *testing.T) {
	stereo := []float32{0.5, 0.5, -0.5, -0.25, 1, 0, 0, -1}
	wantMean := []float32{0.5, -0.375, 0.5, -0.5}
	tests := []struct {
		name         string
		bits, format int
		ext          bool
		tol          float64
	}{
		{"8-bit", 8, waveFormatPCM, false, 1.0 / 100},
		{"16-bit", 16, waveFormatPCM, false, 1.0 / 30000},
		{"24-bit", 24, waveFormatPCM, false, 1e-6},
		{"24-bit extensible", 24, waveFormatPCM, true, 1e-6},
		{"32-bit int", 32, waveFormatPCM, false, 1e-6},
		{"32-bit float", 32, waveFormatFloat, false, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, rate, err := ReadWAV(bytes.NewReader(writeWAV(stereo, 48000, 2, tc.bits, tc.format, tc.ext)))
			if err != nil || rate != 48000 || len(got) != len(wantMean) {
				t.Fatalf("ReadWAV = %v, %d, %v", got, rate, err)
			}
			for i := range wantMean {
				if math.Abs(float64(got[i]-wantMean[i])) > tc.tol {
					t.Errorf("sample %d = %v, want %v", i, got[i], wantMean[i])
				}
			}
		})
	}
}

func TestReadWAVRefusesAFormatBeforeItReadsTheData(t *testing.T) {
	const formatTagOffset, bitsOffset, minutes = 20, 34, 16
	for _, c := range []struct{ format, bits byte }{{waveFormatPCM, 12}, {waveFormatPCM, 64}, {waveFormatFloat, 16}, {2, 16}} {
		b := writeWAV(nil, 8000, 1, 16, waveFormatPCM, false)
		b[formatTagOffset], b[bitsOffset] = c.format, c.bits
		data := &zeroReader{left: minutes * 60 * 8000 * 2}
		binary.LittleEndian.PutUint32(b[len(b)-4:], minutes*60*8000*2)
		_, _, err := ReadWAV(io.MultiReader(bytes.NewReader(b), data))
		if want := fmt.Sprintf("WAV format %d with %d bits is not supported", c.format, c.bits); err == nil || !strings.Contains(err.Error(), want) || data.read > 0 {
			t.Errorf("%d min of format %d with %d bits: error %v after %d data bytes, want %q before the data", minutes, c.format, c.bits, err, data.read, want)
		}
	}
}

func TestReadWAVAcceptsOnlyValidHeaders(t *testing.T) {
	pcm16 := wavChunk("data", []byte{0x00, 0x40, 0x00, 0x80})
	halfAndMinusOne := []float32{0.5, -1}
	good := riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, 8000, 16), pcm16)
	float64Data := wavChunk("data", binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(nil, math.Float64bits(0.25)), math.Float64bits(-0.5)))
	const waveFormatADPCM, subformatTagEnd = 2, 10
	for _, c := range []struct {
		name string
		file []byte
		want []float32
	}{
		{"16-bit PCM", good, halfAndMinusOne},
		{"file cut inside the RIFF header", good[:10], nil},
		{"file cut after the fmt chunk has no data chunk", good[:36], nil},
		{"RIFX is not RIFF", riffFile("RIFX", "WAVE", wavFmt(waveFormatPCM, 1, 8000, 16), pcm16), nil},
		{"AVI is not WAVE", riffFile("RIFF", "AVI ", wavFmt(waveFormatPCM, 1, 8000, 16), pcm16), nil},
		{"data chunk before the fmt chunk", slices.Concat(good[:12], pcm16, good[12:]), nil},
		{"fmt chunk of 8 bytes", riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, 8000, 16)[:8], pcm16), nil},
		{"fmt chunk of 17 bytes has a pad byte", riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, 8000, 16, 0), pcm16), halfAndMinusOne},
		{"extensible fmt chunk with no subformat", riffFile("RIFF", "WAVE", wavFmt(waveFormatExtensible, 1, 8000, 16, 0, 0), pcm16), nil},
		{"extensible fmt chunk that ends after the subformat tag", riffFile("RIFF", "WAVE", wavFmt(waveFormatExtensible, 1, 8000, 16, extensibleTail(16, waveFormatPCM)[:subformatTagEnd]...), pcm16), halfAndMinusOne},
		{"sample rate 0", riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, 0, 16), pcm16), nil},
		{"sample rate 0x80000000 is negative as a 32-bit int", riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, math.MinInt32, 16), pcm16), nil},
		{"sample rate 0xFFFFFFFF is -1 as a 32-bit int", riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, -1, 16), pcm16), nil},
		{"ADPCM", riffFile("RIFF", "WAVE", wavFmt(waveFormatADPCM, 1, 8000, 16), pcm16), nil},
		{"12-bit PCM", riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, 8000, 12), pcm16), nil},
		{"64-bit float", riffFile("RIFF", "WAVE", wavFmt(waveFormatFloat, 1, 8000, 64), float64Data), []float32{0.25, -0.5}},
	} {
		got, _, err := ReadWAV(bytes.NewReader(c.file))
		if c.want == nil && err == nil || c.want != nil && (err != nil || !slices.Equal(got, c.want)) {
			t.Errorf("%s: %v, %v; want %v (nil: an error)", c.name, got, err, c.want)
		}
	}
}

// zeroReader gives left zero bytes and counts the bytes that it gave.
type zeroReader struct{ left, read int64 }

// Read fills p with zeros up to the bytes that are left.
func (z *zeroReader) Read(p []byte) (int, error) {
	if z.left == 0 {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), z.left))
	clear(p[:n])
	z.left -= int64(n)
	z.read += int64(n)
	return n, nil
}

func TestReadWAVWithDataSize0(t *testing.T) {
	const riffSizeAt, dataSizeAt, headerLen = 4, 40, 44
	full := riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, 8000, 16), wavChunk("data", []byte{0x00, 0x40, 0x00, 0x80}))
	stopped := func(riffSize uint32) []byte {
		b := slices.Clone(full)
		binary.LittleEndian.PutUint32(b[riffSizeAt:], riffSize)
		binary.LittleEndian.PutUint32(b[dataSizeAt:], 0)
		return b
	}
	emptyWithList := riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, 1, 8000, 16), slices.Concat(wavChunk("data", nil), wavChunk("LIST", make([]byte, 26))))
	for _, c := range []struct {
		name string
		file []byte
		want []float32
	}{
		{"a recorder that stopped before it wrote the sizes", stopped(0), []float32{0.5, -1}},
		{"a recorder that wrote only the size of the header", stopped(headerLen - 8), []float32{0.5, -1}},
		{"an empty data chunk before a LIST chunk", emptyWithList, []float32{}},
	} {
		if got, _, err := ReadWAV(bytes.NewReader(c.file)); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.want)
		}
	}
}

func TestReadWAVStopsAtTheLengthLimit(t *testing.T) {
	const rate, channels, bits, block = 1000, 2, 16, 32 << 10
	frameBytes := int64(channels * bits / 8)
	limitFrames := int64(30 * 60 * rate)
	hdr := riffFile("RIFF", "WAVE", wavFmt(waveFormatPCM, channels, rate, bits), []byte("data\xff\xff\xff\xff"))
	for _, c := range []struct {
		name   string
		frames int64
	}{
		{"exactly 30 min", limitFrames},
		{"31 min", 31 * 60 * rate},
	} {
		z := &zeroReader{left: c.frames * frameBytes}
		s, _, err := ReadWAV(io.MultiReader(bytes.NewReader(hdr), z))
		if c.frames <= limitFrames {
			if err != nil || int64(len(s)) != c.frames {
				t.Errorf("%s: %d samples, %v; want %d samples", c.name, len(s), err, c.frames)
			}
			continue
		}
		if !errors.Is(err, errTooLong) {
			t.Errorf("%s: %v, want errTooLong", c.name, err)
		}
		if most := (limitFrames+1)*frameBytes + block; z.read > most {
			t.Errorf("%s: read %d data bytes, want at most %d: a 2 h WAV must not fill the memory before the limit", c.name, z.read, most)
		}
	}
}

// oldReadWAV is the ReadWAV that reads the whole data chunk, converts it to
// interleaved float32 and then mixes it to mono. It is the reference for
// [ReadWAV].
func oldReadWAV(r io.Reader) ([]float32, int, error) {
	// Step 1: Check the RIFF WAVE header.
	var hdr [12]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil || string(hdr[:4]) != "RIFF" || string(hdr[8:]) != "WAVE" {
		return nil, 0, errors.New("piezotone: not a RIFF WAVE file")
	}
	// Step 2: Read the chunks up to the data chunk.
	var format, channels, bits, rate int
	for {
		var ch [8]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			return nil, 0, errors.New("piezotone: WAV file has no data chunk")
		}
		size := int64(binary.LittleEndian.Uint32(ch[4:]))
		switch string(ch[:4]) {
		case "fmt ":
			// Step 2.1: Read the format, channels, rate and bits.
			if size < 16 || size > 1024 {
				return nil, 0, fmt.Errorf("piezotone: WAV fmt chunk has a bad size %d", size)
			}
			b := make([]byte, size+size%2)
			if _, err := io.ReadFull(r, b); err != nil {
				return nil, 0, fmt.Errorf("piezotone: WAV fmt chunk: %w", err)
			}
			format = int(binary.LittleEndian.Uint16(b))
			channels = int(binary.LittleEndian.Uint16(b[2:]))
			rate = int(binary.LittleEndian.Uint32(b[4:]))
			bits = int(binary.LittleEndian.Uint16(b[14:]))
			if format == waveFormatExtensible && size >= 26 {
				format = int(binary.LittleEndian.Uint16(b[24:]))
			}
		case "data":
			// Step 2.2: Read the data up to the length limit, then mix to mono.
			if channels == 0 || rate == 0 {
				return nil, 0, errors.New("piezotone: WAV data chunk before a valid fmt chunk")
			}
			if err := wavFormatError(format, bits); err != nil {
				return nil, 0, err
			}
			bytesPastTheLimit := int64(maxSamples(rate)+1) * int64(channels) * int64(bits/8)
			data, err := io.ReadAll(io.LimitReader(r, min(size, bytesPastTheLimit)))
			if err != nil {
				return nil, 0, err
			}
			if int64(len(data)) == bytesPastTheLimit {
				return nil, 0, errTooLong
			}
			return oldMono(oldPCMSamples(data, format, bits/8), channels), rate, nil
		default:
			// Step 2.3: Skip the chunk and its pad byte.
			if _, err := io.CopyN(io.Discard, r, size+size%2); err != nil {
				return nil, 0, errors.New("piezotone: WAV file has no data chunk")
			}
		}
	}
}

// oldPCMSamples is the pcmSamples of [oldReadWAV].
func oldPCMSamples(b []byte, format, w int) []float32 {
	s := make([]float32, len(b)/w)
	for i := range s {
		p := b[i*w:]
		switch {
		case format == waveFormatPCM && w == 1:
			s[i] = float32(int(p[0])-128) / 128
		case format == waveFormatPCM && w == 2:
			s[i] = float32(int16(binary.LittleEndian.Uint16(p))) / (1 << 15)
		case format == waveFormatPCM && w == 3:
			s[i] = float32(int32(uint32(p[0])<<8|uint32(p[1])<<16|uint32(p[2])<<24)>>8) / (1 << 23)
		case format == waveFormatPCM && w == 4:
			s[i] = float32(float64(int32(binary.LittleEndian.Uint32(p))) / (1 << 31))
		case format == waveFormatFloat && w == 4:
			s[i] = math.Float32frombits(binary.LittleEndian.Uint32(p))
		case format == waveFormatFloat && w == 8:
			s[i] = float32(math.Float64frombits(binary.LittleEndian.Uint64(p)))
		}
	}
	return s
}

// oldMono is the mono of [oldReadWAV].
func oldMono(s []float32, channels int) []float32 {
	if channels == 1 {
		return s
	}
	out := make([]float32, len(s)/channels)
	for i := range out {
		var sum float32
		for _, v := range s[i*channels : (i+1)*channels] {
			sum += v
		}
		out[i] = sum / float32(channels)
	}
	return out
}

// onlyReader hides every method of r but Read.
type onlyReader struct{ r io.Reader }

// Read reads from the hidden reader.
func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

func TestReadWAVMatchesTheOldCode(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 4))
	formats := []struct{ format, bits int }{
		{waveFormatPCM, 8}, {waveFormatPCM, 16}, {waveFormatPCM, 24}, {waveFormatPCM, 32},
		{waveFormatFloat, 32}, {waveFormatFloat, 64},
		{waveFormatPCM, 12}, {waveFormatPCM, 40}, {waveFormatFloat, 16}, {2, 16}, {waveFormatPCM, 4}, {waveFormatPCM, 0},
	}
	for trial := range 3000 {
		f := formats[r.IntN(len(formats))]
		channels := 1 + r.IntN(4)
		if r.IntN(20) == 0 {
			channels = 1 + r.IntN(70)
		}
		n := r.IntN(5000)
		if r.IntN(8) == 0 {
			n = r.IntN(10)
		}
		data := make([]byte, n)
		for i := range data {
			data[i] = byte(r.Uint32())
		}
		if r.IntN(4) == 0 {
			for i := range data {
				data[i] = []byte{0x00, 0x80, 0xFF, 0x7F}[r.IntN(4)]
			}
		}
		size := uint32(len(data))
		if r.IntN(4) == 0 {
			size = uint32(r.Int64N(1 << 32))
		}
		file := riffFile("RIFF", "WAVE", wavFmt(f.format, channels, 1+r.IntN(96000), f.bits), binary.LittleEndian.AppendUint32([]byte("data"), size))
		file = append(file, data...)
		want, wantRate, wantErr := oldReadWAV(bytes.NewReader(file))
		for _, in := range []io.Reader{bytes.NewReader(file), onlyReader{bytes.NewReader(file)}} {
			got, rate, err := ReadWAV(in)
			sameErr := (err == nil) == (wantErr == nil) && (err == nil || err.Error() == wantErr.Error())
			sameBits := len(got) == len(want)
			for i := 0; sameBits && i < len(got); i++ {
				sameBits = math.Float32bits(got[i]) == math.Float32bits(want[i])
			}
			if !sameErr || !sameBits || rate != wantRate {
				t.Fatalf("trial %d (format %d, %d bits, %d channels, %d bytes): ReadWAV = %d samples, %d Hz, %v; want %d samples, %d Hz, %v", trial, f.format, f.bits, channels, len(data), len(got), rate, err, len(want), wantRate, wantErr)
			}
		}
	}
}

func TestReadWAVReturnsTheErrorOfACutStream(t *testing.T) {
	const block = 16 << 10
	b := writeWAV(make([]float32, block), 44100, 1, 16, waveFormatPCM, false)
	header := len(b) - 2*block
	for _, cut := range []int{header + block/2, header + block} {
		for _, withData := range []bool{false, true} {
			r := io.MultiReader(bytes.NewReader(b[:cut]), iotest.ErrReader(io.ErrUnexpectedEOF))
			if withData {
				r = iotest.DataErrReader(r)
			}
			if s, _, err := ReadWAV(r); err != io.ErrUnexpectedEOF {
				t.Errorf("cut at byte %d, error with the last data %v: %d samples, error %v; want %v, as from a cut gzip or HTTP stream", cut, withData, len(s), err, io.ErrUnexpectedEOF)
			}
		}
	}
}

func TestReadWAVAllocatesLittleMoreThanTheMonoOutput(t *testing.T) {
	const rate, seconds = 44100, 10
	stereo := make([]float32, 2*rate*seconds)
	for i := range stereo {
		stereo[i] = float32(math.Sin(float64(i) / 7))
	}
	for _, channels := range []int{1, 2} {
		file := writeWAV(stereo[:channels*rate*seconds], rate, channels, 16, waveFormatPCM, false)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		s, _, err := Decode(file)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatal(err)
		}
		outBytes := uint64(4 * len(s))
		if got, most := after.TotalAlloc-before.TotalAlloc, outBytes+256<<10; got > most {
			t.Errorf("%d channels: Decode allocated %d bytes, want at most %d: only the mono output and a small buffer", channels, got, most)
		}
	}
}

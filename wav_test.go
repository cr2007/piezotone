package piezotone

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
)

func writeWAV(samples []float32, rate, channels, bits, format int, extensible bool) []byte {
	var data bytes.Buffer
	for _, s := range samples {
		switch {
		case format == waveFormatFloat:
			binary.Write(&data, binary.LittleEndian, s)
		case bits == 8:
			data.WriteByte(byte(int(math.Round(float64(s)*127)) + 128))
		case bits == 16:
			binary.Write(&data, binary.LittleEndian, int16(math.Round(float64(s)*32767)))
		case bits == 24:
			v := int32(math.Round(float64(s) * 8388607))
			data.Write([]byte{byte(v), byte(v >> 8), byte(v >> 16)})
		case bits == 32:
			binary.Write(&data, binary.LittleEndian, int32(math.Round(float64(s)*2147483647)))
		}
	}
	align := channels * bits / 8
	fmtc := new(bytes.Buffer)
	tag := format
	if extensible {
		tag = waveFormatExtensible
	}
	binary.Write(fmtc, binary.LittleEndian, []uint16{uint16(tag), uint16(channels)})
	binary.Write(fmtc, binary.LittleEndian, []uint32{uint32(rate), uint32(rate * align)})
	binary.Write(fmtc, binary.LittleEndian, []uint16{uint16(align), uint16(bits)})
	if extensible {
		binary.Write(fmtc, binary.LittleEndian, []uint16{22, uint16(bits), 0, 0, uint16(format)})
		restOfSubformatGUID := make([]byte, 14)
		fmtc.Write(restOfSubformatGUID)
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(4+8+fmtc.Len()+8+3+1+8+data.Len()))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, uint32(fmtc.Len()))
	b.Write(fmtc.Bytes())
	oddChunkWithPadByte := []byte("JUNK\x03\x00\x00\x00\x01\x02\x03\x00")
	b.Write(oddChunkWithPadByte)
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(data.Len()))
	b.Write(data.Bytes())
	return b.Bytes()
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

func TestReadWAVRefusesBadFiles(t *testing.T) {
	good := writeWAV([]float32{0.1, 0.2}, 44100, 1, 16, waveFormatPCM, false)
	adpcm := bytes.Clone(good)
	const formatTagOffset, waveFormatADPCM = 20, 2
	adpcm[formatTagOffset] = waveFormatADPCM
	for name, b := range map[string][]byte{
		"not RIFF":        []byte("RIFX0000WAVE"),
		"short":           good[:10],
		"no data chunk":   good[:36],
		"ADPCM":           adpcm,
		"data before fmt": append([]byte("RIFF\x00\x00\x00\x00WAVEdata\x02\x00\x00\x00\x00\x00"), good[12:]...),
	} {
		if _, _, err := ReadWAV(bytes.NewReader(b)); err == nil {
			t.Errorf("%s: no error", name)
		}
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

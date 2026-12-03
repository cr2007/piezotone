package piezotone

import (
	"bytes"
	"encoding/binary"
	"math"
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

func TestReadWAV(t *testing.T) {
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

func TestReadWAVMono(t *testing.T) {
	got, rate, err := ReadWAV(bytes.NewReader(writeWAV([]float32{0.25, -0.5}, 44100, 1, 32, waveFormatFloat, false)))
	if err != nil || rate != 44100 || len(got) != 2 || got[0] != 0.25 || got[1] != -0.5 {
		t.Errorf("ReadWAV = %v, %d, %v", got, rate, err)
	}
}

func TestReadWAVErrors(t *testing.T) {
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

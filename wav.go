package piezotone

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
)

const (
	waveFormatPCM        = 1
	waveFormatFloat      = 3
	waveFormatExtensible = 0xFFFE
)

// ReadWAV reads a RIFF WAVE file with integer PCM (8, 16, 24 or 32 bit) or
// float samples (32 or 64 bit), in any channel count. It mixes the channels
// down to mono and returns the samples and the sample rate. Integer PCM is in
// [-1, 1]; float samples are as in the file. It stops with an error at the
// first frame past the 30 min limit.
func ReadWAV(r io.Reader) ([]float32, int, error) {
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
				subformatTag := int(binary.LittleEndian.Uint16(b[24:]))
				format = subformatTag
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
			return mono(pcmSamples(data, format, bits/8), channels), rate, nil
		default:
			// Step 2.3: Skip the chunk and its pad byte.
			if _, err := io.CopyN(io.Discard, r, size+size%2); err != nil {
				return nil, 0, errors.New("piezotone: WAV file has no data chunk")
			}
		}
	}
}

// wavFormatError returns an error for a format and bit depth that
// [pcmSamples] cannot convert, or nil.
func wavFormatError(format, bits int) error {
	isInt := format == waveFormatPCM && slices.Contains([]int{8, 16, 24, 32}, bits)
	isFloat := format == waveFormatFloat && (bits == 32 || bits == 64)
	if isInt || isFloat {
		return nil
	}
	return fmt.Errorf("piezotone: WAV format %d with %d bits is not supported; use integer PCM of 8 to 32 bits, or float", format, bits)
}

// pcmSamples converts little-endian WAV samples of w bytes, in a format that
// [wavFormatError] accepts, to float32. Integer PCM goes to [-1, 1].
func pcmSamples(b []byte, format, w int) []float32 {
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

// mono returns the mean of the channels of each frame of the interleaved
// samples s. For one channel it returns s.
func mono(s []float32, channels int) []float32 {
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

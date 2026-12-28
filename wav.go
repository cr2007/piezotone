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
// [-1, 1]; float samples are as in the file. A data size of 0 in a file
// whose RIFF size ends at or before the data comes from a recorder that
// stopped early: ReadWAV then reads to the end of r. It stops with an error
// at the first frame past the 30 min limit.
func ReadWAV(r io.Reader) ([]float32, int, error) {
	// Step 1: Check the RIFF WAVE header.
	var hdr [12]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil || string(hdr[:4]) != "RIFF" || string(hdr[8:]) != "WAVE" {
		return nil, 0, errors.New("piezotone: not a RIFF WAVE file")
	}
	const sizeFieldEnd = 8
	pos, riffEnd := int64(len(hdr)), sizeFieldEnd+int64(binary.LittleEndian.Uint32(hdr[4:]))
	// Step 2: Read the chunks up to the data chunk.
	var format, channels, bits, rate int
	for {
		var ch [8]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			return nil, 0, errors.New("piezotone: WAV file has no data chunk")
		}
		size := int64(binary.LittleEndian.Uint32(ch[4:]))
		pos += int64(len(ch))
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
			if validRate := rate > 0 && rate <= math.MaxInt32; channels == 0 || !validRate {
				return nil, 0, errors.New("piezotone: WAV data chunk before a valid fmt chunk")
			}
			if err := wavFormatError(format, bits); err != nil {
				return nil, 0, err
			}
			if sizesNotWritten := size == 0 && riffEnd <= pos; sizesNotWritten {
				size = math.MaxInt64
			}
			frame := int64(channels * bits / 8)
			n := min(size, int64(maxSamples(rate)+1)*frame)
			room := int64(0)
			if l, ok := r.(interface{ Len() int }); ok {
				room = min(n, int64(l.Len())) / frame
			}
			s, err := readMono(io.LimitReader(r, n), format, bits/8, channels, room)
			if err != nil {
				return nil, 0, err
			}
			if len(s) > maxSamples(rate) {
				return nil, 0, errTooLong
			}
			return s, rate, nil
		default:
			// Step 2.3: Skip the chunk and its pad byte.
			if _, err := io.CopyN(io.Discard, r, size+size%2); err != nil {
				return nil, 0, errors.New("piezotone: WAV file has no data chunk")
			}
		}
		pos += size + size%2
	}
}

// readMono reads the WAV samples of w bytes in r, in a format that
// [wavFormatError] accepts, converts them to float32 and mixes each frame of
// channels to mono. Integer PCM goes to [-1, 1]. Room is the expected count
// of frames.
func readMono(r io.Reader, format, w, channels int, room int64) ([]float32, error) {
	// Step 1: Make buffers for one block of whole frames.
	frame := channels * w
	buf := make([]byte, max(1, 16<<10/frame)*frame)
	block := make([]float32, len(buf)/w)
	out := make([]float32, 0, room)
	// Step 2: Read, convert and mix one block at a time.
	for {
		k, err := 0, error(nil)
		for k < len(buf) && err == nil {
			var n int
			n, err = r.Read(buf[k:])
			k += n
		}
		k -= k % frame
		pcmSamples(block, buf[:k], format, w)
		out = appendMono(out, block[:k/w], channels)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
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

// pcmSamples converts the little-endian WAV samples in b, w bytes each, in a
// format that [wavFormatError] accepts, to float32 in dst. Integer PCM goes
// to [-1, 1].
func pcmSamples(dst []float32, b []byte, format, w int) {
	dst = dst[:len(b)/w]
	switch {
	case format == waveFormatPCM && w == 1:
		for i, v := range b {
			dst[i] = float32(int(v)-128) / 128
		}
	case format == waveFormatPCM && w == 2:
		for i := range dst {
			dst[i] = float32(int16(binary.LittleEndian.Uint16(b[2*i:]))) / (1 << 15)
		}
	case format == waveFormatPCM && w == 3:
		for i := range dst {
			p := b[3*i : 3*i+3]
			dst[i] = float32(int32(uint32(p[0])<<8|uint32(p[1])<<16|uint32(p[2])<<24)>>8) / (1 << 23)
		}
	case format == waveFormatPCM && w == 4:
		for i := range dst {
			dst[i] = float32(float64(int32(binary.LittleEndian.Uint32(b[4*i:]))) / (1 << 31))
		}
	case format == waveFormatFloat && w == 4:
		for i := range dst {
			dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
		}
	case format == waveFormatFloat && w == 8:
		for i := range dst {
			dst[i] = float32(math.Float64frombits(binary.LittleEndian.Uint64(b[8*i:])))
		}
	}
}

// appendMono appends the mean of the channels of each frame of the
// interleaved samples s to out and returns the result. For one channel it
// appends s.
func appendMono(out, s []float32, channels int) []float32 {
	if channels == 1 {
		return append(out, s...)
	}
	out = slices.Grow(out, len(s)/channels)
	for i := 0; i+channels <= len(s); i += channels {
		var sum float32
		for _, v := range s[i : i+channels] {
			sum += v
		}
		out = append(out, sum/float32(channels))
	}
	return out
}

package piezotone

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/jfreymuth/oggvorbis"
	"github.com/mewkiz/flac"
	mp3 "github.com/tphakala/go-mp3"
)

const maxAudioMinutes, maxRateForTheLimit = 30, 48000

var errTooLong = fmt.Errorf("piezotone: the audio is longer than %d min, or %d min at %d Hz for a higher rate", maxAudioMinutes, maxAudioMinutes, maxRateForTheLimit)

func tooLong(samples, rate int) bool { return samples > maxSamples(rate) }

func maxSamples(rate int) int { return maxAudioMinutes * 60 * min(rate, maxRateForTheLimit) }

func withRoomFor(claimed int64, rate int) []float32 {
	return make([]float32, 0, min(max(claimed, 0), int64(maxSamples(rate)+1)))
}

// IsMIDI reports whether b starts like a standard MIDI file.
func IsMIDI(b []byte) bool { return bytes.HasPrefix(b, []byte("MThd")) }

// Decode reads a WAV, MP3, FLAC or Ogg Vorbis file. It finds the format from
// the first bytes, mixes the channels down to mono and returns the samples
// and the sample rate. Integer PCM is in [-1, 1]; float WAV and lossy data
// can go past it. It stops with an error after 30 min of compressed audio, or
// after 30 min of 48 kHz samples at a higher rate.
func Decode(b []byte) ([]float32, int, error) {
	isWAV := len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE"
	switch {
	case isWAV:
		return ReadWAV(bytes.NewReader(b))
	case bytes.HasPrefix(b, []byte("fLaC")):
		return decodeFLAC(b)
	case bytes.HasPrefix(b, []byte("OggS")):
		return decodeOgg(b)
	case bytes.HasPrefix(b, []byte("ID3")), len(b) >= 2 && b[0] == 0xFF && b[1]&0xE0 == 0xE0:
		return decodeMP3(b)
	}
	return nil, 0, errors.New("piezotone: unknown file format; use MIDI, WAV, MP3, FLAC or Ogg Vorbis")
}

func decodeMP3(b []byte) ([]float32, int, error) {
	const id3v1Size = 128
	if hasID3v1 := len(b) >= id3v1Size && string(b[len(b)-id3v1Size:len(b)-id3v1Size+3]) == "TAG"; hasID3v1 {
		b = b[:len(b)-id3v1Size]
	}
	d := mp3.NewDecoder()
	pcm := make([]float32, 1152*2)
	var out []float32
	rate, skip, pad := 0, 0, 0
	for pos := 0; pos < len(b); {
		n, info, err := d.DecodeFrame(b[pos:], pcm)
		if err != nil && !errors.Is(err, mp3.ErrUnsupported) {
			return nil, 0, fmt.Errorf("piezotone: MP3: %w", err)
		}
		if info.FrameBytes == 0 {
			break
		}
		frame := b[pos+info.FrameOffset : pos+info.FrameBytes]
		pos += info.FrameBytes
		if n == 0 {
			continue
		}
		if rate != 0 && info.SampleRate != rate {
			return nil, 0, fmt.Errorf("piezotone: MP3: the sample rate changes from %d Hz to %d Hz", rate, info.SampleRate)
		}
		first := rate == 0
		rate = info.SampleRate
		if first {
			var isTagFrame bool
			if skip, pad, isTagFrame = lameTag(frame); isTagFrame {
				continue
			}
		}
		out = append(out, mono(pcm[:n*info.Channels], info.Channels)...)
		if tooLong(len(out), rate) {
			return nil, 0, errTooLong
		}
	}
	if rate == 0 {
		return nil, 0, errors.New("piezotone: MP3: no Layer III frames")
	}
	out = out[min(skip, len(out)):]
	return out[:len(out)-min(pad, len(out))], rate, nil
}

func lameTag(frame []byte) (skip, pad int, ok bool) {
	const header, crc, maxSideInfo, idLen = 4, 2, 32, 4
	search := frame[:min(len(frame), header+crc+maxSideInfo+idLen)]
	i := bytes.Index(search, []byte("Xing"))
	if i < 0 {
		i = bytes.Index(search, []byte("Info"))
	}
	if i < 0 || len(frame) < i+8 {
		return 0, 0, false
	}
	flags, off := binary.BigEndian.Uint32(frame[i+4:]), i+8
	const framesField, bytesField, tocField, qualityField = 4, 4, 100, 4
	for bit, size := range []int{framesField, bytesField, tocField, qualityField} {
		if flags&(1<<bit) != 0 {
			off += size
		}
	}
	if len(frame) < off+24 {
		return 0, 0, true
	}
	encoder := string(frame[off : off+4])
	hasLAMETag := encoder == "LAME" || encoder == "Lavf" || encoder == "Lavc"
	if !hasLAMETag {
		return 0, 0, true
	}
	x := frame[off+21:]
	delay, padding := int(x[0])<<4|int(x[1])>>4, int(x[1]&0x0F)<<8|int(x[2])
	const decoderDelay = 529
	return delay + decoderDelay, max(0, padding-decoderDelay), true
}

func decodeFLAC(b []byte) ([]float32, int, error) {
	st, err := flac.New(bytes.NewReader(b))
	if err != nil {
		return nil, 0, fmt.Errorf("piezotone: FLAC: %w", err)
	}
	if st.Info.BitsPerSample < 4 {
		return nil, 0, fmt.Errorf("piezotone: FLAC: %d bits per sample", st.Info.BitsPerSample)
	}
	scale := 1 / float32(int64(1)<<(st.Info.BitsPerSample-1))
	rate := int(st.Info.SampleRate)
	out := withRoomFor(int64(min(st.Info.NSamples, math.MaxInt64)), rate)
	for {
		f, err := st.ParseNext()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, fmt.Errorf("piezotone: FLAC: %w", err)
		}
		for i := range f.Subframes[0].Samples {
			var sum int64
			for _, sub := range f.Subframes {
				sum += int64(sub.Samples[i])
			}
			out = append(out, float32(sum)*scale/float32(len(f.Subframes)))
		}
		if tooLong(len(out), rate) {
			return nil, 0, errTooLong
		}
	}
	return out, rate, nil
}

func decodeOgg(b []byte) (s []float32, rate int, err error) {
	defer func() {
		if p := recover(); p != nil {
			s, rate, err = nil, 0, fmt.Errorf("piezotone: Ogg Vorbis: bad file: %v", p)
		}
	}()
	r, err := oggvorbis.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, 0, fmt.Errorf("piezotone: Ogg Vorbis: %w", err)
	}
	channels := r.Channels()
	if rate = r.SampleRate(); rate <= 0 {
		return nil, 0, fmt.Errorf("piezotone: Ogg Vorbis: sample rate %d Hz", rate)
	}
	buf := make([]float32, 4096*channels)
	s = withRoomFor(r.Length(), rate)
	for {
		n, err := r.Read(buf)
		s = append(s, mono(buf[:n], channels)...)
		switch {
		case tooLong(len(s), rate):
			return nil, 0, errTooLong
		case err == io.EOF:
			return s, rate, nil
		case err != nil:
			return nil, 0, fmt.Errorf("piezotone: Ogg Vorbis: %w", err)
		case n == 0:
			return nil, 0, fmt.Errorf("piezotone: Ogg Vorbis: %w", io.ErrNoProgress)
		}
	}
}

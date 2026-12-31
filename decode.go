package piezotone

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"slices"
	"sync/atomic"

	"github.com/jfreymuth/oggvorbis"
	"github.com/mewkiz/flac"
	mp3 "github.com/tphakala/go-mp3"
)

const maxAudioMinutes, maxRateForTheLimit = 30, 48000

var errTooLong = fmt.Errorf("piezotone: the audio is longer than %d min, or %d min at %d Hz for a higher rate", maxAudioMinutes, maxAudioMinutes, maxRateForTheLimit)

// fullLengthChannels is the most channels that an Ogg Vorbis file at the
// audio limit can have: Vorbis I, section 4.3.9, gives a meaning to 1 to 8.
const fullLengthChannels = 8

var errTooManyChannels = fmt.Errorf("piezotone: Ogg Vorbis: the audio is too long for more than %d channels; give a file with 1 or 2 channels", fullLengthChannels)

// tooLong reports whether samples at rate are longer than the audio limit.
func tooLong(samples, rate int) bool { return samples > maxSamples(rate) }

// maxSamples returns the most samples that the audio limit allows at rate.
func maxSamples(rate int) int { return maxAudioMinutes * 60 * min(rate, maxRateForTheLimit) }

// withRoomFor returns an empty sample slice with room for the claimed count,
// but for no more than one sample past the limit.
func withRoomFor(claimed int64, rate int) []float32 {
	return make([]float32, 0, min(max(claimed, 0), int64(maxSamples(rate)+1)))
}

// IsMIDI reports whether b starts like a standard MIDI file.
func IsMIDI(b []byte) bool { return bytes.HasPrefix(b, []byte("MThd")) }

// Decode reads a WAV, MP3, FLAC or Ogg Vorbis file b, with the format found
// from its first bytes. It returns the samples mixed down to mono and the
// sample rate in Hz. Integer PCM is in [-1, 1]; float WAV and lossy data can
// go past it. It returns an error for audio longer than 30 min (above 48 kHz,
// longer than 30 min of 48 kHz samples) and for a panic in the MP3, FLAC or
// Ogg Vorbis decoder. An MP3 decodes on up to GOMAXPROCS threads.
func Decode(b []byte) (s []float32, rate int, err error) {
	if len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE" {
		return ReadWAV(bytes.NewReader(b))
	}
	format := ""
	defer func() {
		if p := recover(); p != nil {
			s, rate, err = nil, 0, fmt.Errorf("piezotone: %s: bad file: %v", format, p)
		}
	}()
	switch {
	case bytes.HasPrefix(afterID3v2(b), []byte("fLaC")):
		format = "FLAC"
		return decodeFLAC(afterID3v2(b))
	case bytes.HasPrefix(b, []byte("OggS")):
		format = "Ogg Vorbis"
		return decodeOgg(b)
	case bytes.HasPrefix(b, []byte("ID3")), len(b) >= 2 && b[0] == 0xFF && b[1]&0xE0 == 0xE0:
		format = "MP3"
		return decodeMP3(b)
	}
	return nil, 0, errors.New("piezotone: unknown file format; use MIDI, WAV, MP3, FLAC or Ogg Vorbis")
}

// afterID3v2 returns b without an ID3v2 tag at its start. The tag has a header
// of 10 bytes, its size in 4 bytes of 7 bits, and an optional footer of 10
// bytes (ID3v2.4.0 structure, section 3).
func afterID3v2(b []byte) []byte {
	const headerLen, footerFlag, footerLen = 10, 0x10, 10
	if len(b) < headerLen || string(b[:3]) != "ID3" {
		return b
	}
	size := headerLen + int(b[6]&0x7F)<<21 + int(b[7]&0x7F)<<14 + int(b[8]&0x7F)<<7 + int(b[9]&0x7F)
	if b[5]&footerFlag != 0 {
		size += footerLen
	}
	return b[min(size, len(b)):]
}

// decodeMP3 decodes an MP3 file to mono samples and returns them with the
// sample rate. It skips an ID3v1 tag and cuts the encoder delay and padding
// that a LAME tag gives.
func decodeMP3(b []byte) (out []float32, rate int, err error) {
	// Step 1: Remove the ID3v1 tag at the end.
	if id3v1 := len(b) - 128; id3v1 >= 0 && bytes.HasPrefix(b[id3v1:], []byte("TAG")) {
		b = b[:id3v1]
	}
	// Step 2: Decode each frame and mix it down to mono.
	out, rate, skip, pad, pos := decodePlainMP3(b)
	d, pcm := mp3.NewDecoder(), make([]float32, 1152*2)
	for pos < len(b) {
		// Step 2.1: Stop at an error or after the last frame.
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
		// Step 2.2: Refuse a change of the sample rate.
		if rate != 0 && info.SampleRate != rate {
			return nil, 0, fmt.Errorf("piezotone: MP3: the sample rate changes from %d Hz to %d Hz", rate, info.SampleRate)
		}
		// Step 2.3: Take the rate, delay and padding from the first frame.
		if rate == 0 {
			rate = info.SampleRate
			var isTagFrame bool
			if skip, pad, isTagFrame = lameTag(frame); isTagFrame {
				continue
			}
		}
		// Step 2.4: Add the samples and check the length limit.
		out = appendMono(out, pcm[:n*info.Channels], info.Channels)
		if tooLong(len(out), rate) {
			return nil, 0, errTooLong
		}
	}
	// Step 3: Check for audio, then cut the encoder delay and padding.
	if rate == 0 {
		return nil, 0, errors.New("piezotone: MP3: no Layer III frames")
	}
	out = out[min(skip, len(out)):]
	return out[:len(out)-min(pad, len(out))], rate, nil
}

// decodePlainMP3 decodes the MP3 data b in blocks of frames on all CPUs. It
// returns the mono samples, the sample rate, the samples to skip at the start
// and to cut at the end, and the end of b. It returns zeros when b is not
// plain: in a plain file all frames have one kind, a bit rate and no gap, each
// gives samples, and none uses the scale factors of an old frame. docs/adr/0004
// shows why the samples have the bits of one decoder that decodes all frames.
func decodePlainMP3(b []byte) (out []float32, rate, skip, pad, end int) {
	// Step 1: Find the start of each frame and the end of the last.
	const warmUp, mpeg1, noCRC, intensityStereo, privateBits = 10, 0x08, 0x01, 0x10, 0x70
	finder := mp3.NewDecoder()
	samples, first, _ := finder.DecodeFrame(b, nil)
	at := []int{first.FrameOffset}
	for f, pos := first, 0; f.Layer != 0; _, f, _ = finder.DecodeFrame(b[pos:], nil) {
		h, hasGap := b[pos+f.FrameOffset:], pos+f.FrameOffset != at[len(at)-1]
		otherKind := f.Channels != first.Channels || f.SampleRate != first.SampleRate
		needsOtherFrames := f.Bitrate == 0 || h[3]&intensityStereo != 0 || f.SampleRate == 8000 || h[1]&mpeg1 != 0 && h[7-2*(h[1]&noCRC)]&privateBits != 0
		if hasGap || otherKind || needsOtherFrames || tooLong(len(at)*samples, f.SampleRate) || runtime.GOMAXPROCS(0) == 1 {
			return nil, 0, 0, 0, 0
		}
		pos += f.FrameBytes
		at = append(at, pos)
	}
	// Step 2: Decode each block after a warm-up on the frames before it.
	var failed atomic.Bool
	out = make([]float32, (len(at)-1)*samples)
	inBlocks(len(at)-1, func() func(from, to int) {
		return func(from, to int) {
			defer func() { failed.CompareAndSwap(false, recover() != nil) }()
			d, pcm := mp3.NewDecoder(), make([]float32, 1152*2)
			for i := max(0, from-warmUp); i < to && !failed.Load(); i++ {
				n, _, _ := d.DecodeFrame(b[at[i]:at[i+1]], pcm)
				failed.CompareAndSwap(false, n == 0 && i >= from-2)
				if i >= from {
					appendMono(out[:i*samples], pcm[:n*first.Channels], first.Channels)
				}
			}
		}
	})
	if len(out) == 0 || failed.Load() {
		return nil, 0, 0, 0, 0
	}
	// Step 3: Read the delay and padding from the first frame.
	skip, pad, isTagFrame := lameTag(b[at[0]:at[1]])
	if isTagFrame {
		skip += samples
	}
	return out, first.SampleRate, skip, pad, len(b)
}

// lameTag reads the Xing or Info tag of the first MP3 frame. It returns the
// samples to skip at the start and to cut at the end, and reports whether
// frame is a tag frame. A tag frame holds no audio.
func lameTag(frame []byte) (skip, pad int, ok bool) {
	// Step 1: Find the Xing or Info ID after the side information.
	const header, crc, maxSideInfo, idLen = 4, 2, 32, 4
	search := frame[:min(len(frame), header+crc+maxSideInfo+idLen)]
	i := bytes.Index(search, []byte("Xing"))
	if i < 0 {
		i = bytes.Index(search, []byte("Info"))
	}
	if i < 0 || len(frame) < i+8 {
		return 0, 0, false
	}
	// Step 2: Skip the optional fields that the flags mark.
	flags, off := binary.BigEndian.Uint32(frame[i+4:]), i+8
	const framesField, bytesField, tocField, qualityField = 4, 4, 100, 4
	for bit, size := range []int{framesField, bytesField, tocField, qualityField} {
		if flags&(1<<bit) != 0 {
			off += size
		}
	}
	// Step 3: Read the delay and padding of a LAME or FFmpeg tag.
	if len(frame) < off+24 || !slices.Contains([]string{"LAME", "Lavf", "Lavc"}, string(frame[off:off+4])) {
		return 0, 0, true
	}
	x := frame[off+21:]
	delay, padding := int(x[0])<<4|int(x[1])>>4, int(x[1]&0x0F)<<8|int(x[2])
	const decoderDelay = 529
	return delay + decoderDelay, max(0, padding-decoderDelay), true
}

// decodeFLAC decodes a FLAC file to mono samples in [-1, 1] and returns them
// with the sample rate. Each frame has its own bits per sample. A frame with
// another sample rate than the stream is an error.
func decodeFLAC(b []byte) (out []float32, rate int, err error) {
	// Step 1: Read the stream header.
	st, err := flac.New(bytes.NewReader(b))
	if err != nil {
		return nil, 0, fmt.Errorf("piezotone: FLAC: %w", err)
	}
	if canRead := []uint8{8, 12, 16, 20, 24}; !slices.Contains(canRead, st.Info.BitsPerSample) {
		return nil, 0, fmt.Errorf("piezotone: FLAC: %d bits per sample are not supported; convert the file to 16 or 24 bits", st.Info.BitsPerSample)
	}
	rate = int(st.Info.SampleRate)
	// Step 2: Decode each frame and take the mean of its channels.
	out = withRoomFor(int64(min(st.Info.NSamples, math.MaxInt64)), rate)
	for {
		f, err := st.ParseNext()
		if err == io.EOF {
			return out, rate, nil
		}
		if err != nil {
			return nil, 0, fmt.Errorf("piezotone: FLAC: %w", err)
		}
		if f.SampleRate != 0 && int(f.SampleRate) != rate {
			return nil, 0, fmt.Errorf("piezotone: FLAC: the sample rate changes from %d Hz to %d Hz", rate, f.SampleRate)
		}
		scale := 1 / float32(int64(1)<<(cmp.Or(f.BitsPerSample, st.Info.BitsPerSample)-1))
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
}

// decodeOgg decodes an Ogg Vorbis file to mono samples and returns them with
// the sample rate. The library works per channel, so above
// [fullLengthChannels] the length limit goes down with the channel count.
func decodeOgg(b []byte) (s []float32, rate int, err error) {
	// Step 1: Read the stream header.
	if isOpus := len(b) >= 36 && string(b[28:36]) == "OpusHead"; isOpus {
		return nil, 0, errors.New("piezotone: Ogg Opus is not supported; convert the file to Ogg Vorbis or WAV")
	}
	r, err := oggvorbis.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, 0, fmt.Errorf("piezotone: Ogg Vorbis: %w", err)
	}
	channels := r.Channels()
	if rate = r.SampleRate(); rate <= 0 {
		return nil, 0, fmt.Errorf("piezotone: Ogg Vorbis: sample rate %d Hz", rate)
	}
	// Step 2: Read and mix down until the end or the length limit.
	buf := make([]float32, 4096*channels)
	s = withRoomFor(r.Length(), rate)
	for {
		n, err := r.Read(buf)
		s = appendMono(s, buf[:n], channels)
		switch {
		case tooLong(len(s), rate):
			return nil, 0, errTooLong
		case len(s) > maxSamples(rate)*fullLengthChannels/max(channels, fullLengthChannels):
			return nil, 0, errTooManyChannels
		case err == io.EOF:
			return s, rate, nil
		case err != nil:
			return nil, 0, fmt.Errorf("piezotone: Ogg Vorbis: %w", err)
		case n == 0:
			return nil, 0, fmt.Errorf("piezotone: Ogg Vorbis: %w", io.ErrNoProgress)
		}
	}
}

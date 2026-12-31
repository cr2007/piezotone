# 4. Decode audio with pure Go decoders and match ffmpeg

Status: accepted, 2026-11 (commits 4bb47e7, e2f29c3, f6b8b3d)

## Context

The module must stay cgo-free and read the files people have: WAV, MP3, FLAC and Ogg Vorbis. Note times must match the audio that people hear, so the samples must start where ffmpeg starts them.

## Decision

- Decode finds the format from the first bytes, not from the file name. Some tag programs put an ID3v2 tag in front of FLAC data, so Decode looks for `fLaC` after such a tag. Any other file that starts with an ID3v2 tag is MP3.
- WAV (`ReadWAV`, own reader): integer PCM of 8, 16, 24 or 32 bits and float of 32 or 64 bits. For WAVE_FORMAT_EXTENSIBLE (0xFFFE), the format is the first 2 bytes of the subformat GUID. Chunks of odd size have a pad byte. A data chunk shorter than its size is read as it is: some writers leave the size wrong. A recorder that stops early leaves a data size of 0. When the RIFF size also ends at or before the data, ReadWAV reads to the end of the file; else the file is empty.
- MP3 (github.com/tphakala/go-mp3):
  - go-mp3 v0.4.0 skips the last frame when a 128-byte ID3v1 tag (id3.org/ID3v1) follows it. Decode cuts the tag first. go-mp3 v0.5.0 keeps that frame (tphakala/go-mp3#114), and v0.6.0 gives the same samples without the cut on 3 test files, but tphakala/go-mp3#113 is still open.
  - The first frame can be a Xing or Info frame. It holds no audio, so Decode skips it. When it has a LAME tag, Decode cuts the encoder delay plus the 529-sample decoder delay at the start, and the padding minus 529 at the end, as ffmpeg does. Source: the LAME Mp3 Info Tag rev 1 specification, http://gabriel.mp3-tech.org/mp3infotag.html. The tag is after the header (4 bytes), the CRC (2) and the side info (up to 32); the frames, bytes, TOC and quality fields (4, 4, 100 and 4 bytes) are there when their flag bits are set.
  - A plain stream decodes in blocks of 64 frames on all CPUs (`decodePlainMP3`). One pass over the headers finds the frames. Each block has its own decoder, which starts 10 frames early and drops those samples. All other data goes through the loop with one decoder, also after a panic in a block. "Why MP3 blocks give the same samples" below has the conditions.
- FLAC (github.com/mewkiz/flac): 8, 12, 16, 20 or 24 bits per sample. FLAC allows 4 to 32, but mewkiz/flac v1.0.14 refuses the frame header code for 32 bits and reads 0 bits for the code "as STREAMINFO", which the other depths need (frame/frame.go:324-363). Decode refuses these files with an error that says what to do. Channels are summed in int64 before the scale. A frame header has its own bits per sample and sample rate, which can differ from STREAMINFO (RFC 9639, section 9). Decode scales each frame by its own bits per sample: before 2026-12-28 it used STREAMINFO, so a 24-bit frame after 16-bit frames was 256 times too loud. As for MP3, a frame with another sample rate is an error.
- Ogg Vorbis (github.com/jfreymuth/oggvorbis). oggvorbis v1.0.6 does not check the identification header: a channel count of 0 divides by zero (reader.go:202), and an end page granule below the decoded position cuts a slice at a negative index (reader.go:160). Decode turns a panic in oggvorbis into an error, and refuses a sample rate of 0, which the library also accepts (vorbis/header.go:24). A rate of 0 gave the error "longer than 30 min" for a 1 s file.
- An Ogg Vorbis file with more than 8 channels has a shorter length limit: 30 min times 8, divided by the channel count. oggvorbis runs one inverse MDCT per channel, also for silence, so the cost of a file grows with the channel count, and the 30 min limit counts mono samples. A crafted file of 165 KB with 255 channels and 30 min of silence took 13 min of CPU time; now it stops after 29 s of CPU time (measured on 2026-12-31). Vorbis I, section 4.3.9, gives a meaning to 1 to 8 channels only, so no ordinary file gets the shorter limit. FLAC has at most 8 channels.
- An MP3 whose sample rate changes between frames is an error. go-mp3 reads any valid frame header, so two joined files of 44.1 kHz and 22.05 kHz gave 3.11 s of samples at 22.05 kHz for 2 s of audio.
- A panic in any decoder library becomes an error: Decode defers one recover around the MP3, FLAC and Ogg Vorbis decoders. go-mp3 v0.4.0 panicked with "index out of range [504] with length 504" in `l3Reorder` on one MPEG-2.5 8 kHz frame with a mixed short block (tphakala/go-mp3#121, fixed in v0.5.0). go-mp3 v0.6.0 decodes that frame, and no test file makes the FLAC decoder panic, so a recover in each decoder left two recovers that no test reached (issue #31). Now the Ogg Vorbis files with 0 channels and with a bad end granule check the one recover for all three formats. ReadWAV is outside the recover: it uses only the standard library, so a panic in it is a piezotone bug that `FuzzDecode` must find. A recover does not stop a hang or a fatal out-of-memory error; the length limit and the fuzz memory limit are for those.
- All decoders mix the channels down to mono by the mean. Integer PCM is in [-1, 1]; float WAV and lossy data can go past it (the MP3 decoder gives values such as -1.0009).

## Why MP3 blocks give the same samples

go-mp3 v0.6.0 keeps this state between frames (internal/dec/decoder.go): the bit reservoir, the IMDCT overlap, the synthesis memory, the last header and the work memory.

1. The reservoir always holds the last bytes of the main data. When two decoders both decode a frame, both read the same bytes for it. After that frame, their reservoirs are equal.
2. The overlap after a granule depends only on that granule. The synthesis memory has 15 slots and a granule has 18, so it depends on the last granule and the overlap before it. So two good frames make both equal. One MPEG-2 frame has one granule and is not enough.
3. Each block checks that the last 2 frames before it and all its own frames give samples. Block 0 starts as the one decoder does. Thus, block by block, the one decoder also gets samples from these frames, and points 1 and 2 hold at the start of each block. This check is stronger than a compare of samples: equal samples do not show equal reservoirs.
4. A frame reads old work memory in three cases only: intensity stereo, private bits in MPEG-1 side information (go-mp3 shifts them into scfsi), and a mixed block at 8 kHz. A stream with such a frame, or with any frame at 8 kHz, is not plain.
5. Each call gets the bytes of one frame, so go-mp3 cannot search for another one. A free-format frame does not decode alone, and it can be shorter than its side information. A stream with such a frame is not plain.

## Evidence

- Before e2f29c3, the Info frame decoded as 1152 samples of silence, and MP3 notes started about 51 ms late at 44.1 kHz. After it, 9 MP3 variants and 2 real files match ffmpeg with no offset.
- `decdiff.py` of the local `reference-check` skill: 30 ffmpeg encodings, all sample-exact.
- Tests: `TestDecodeFFmpeg` (needs ffmpeg), `wav_test.go`, `FuzzDecode`, the golden tests for each format. `TestDecodeBadOggHeaderIsAnError` patches `testdata/sine440-mono.ogg` (1 s, 440 Hz, written by libsndfile). `TestOggvorbisStillPanicsSoATestReachesTheDecodeRecover` fails when oggvorbis stops panicking on two of those files, because then no test reaches the recover in Decode. `TestDecodeMP3WithTwoSampleRatesIsAnError`. `TestDecodeMP3MixedBlockAt8kHzDecodes` crashed with a stack trace before the MP3 recover, gave an error after it, and decodes 2304 samples on go-mp3 v0.6.0. The malformed MPEG-2 input of gopxl/beep#209 (a hajimehoshi/go-mp3 panic) gives an error, not a panic, on go-mp3 v0.4.0.
- Update from go-mp3 v0.4.0 to v0.6.0: 62 MP3 files (the test inputs, the CLI fixture and 52 ffmpeg encodings: mono and stereo, 8 to 48 kHz, CBR and VBR, ID3v1, with and without a LAME tag) decoded with both versions. 57 give the same float32 samples. 4 files from the go-mp3 v0.4.0 encoder differ in about 1620 samples (at most 0.1): v0.5.0 reads the last Huffman code of a full frame correctly (tphakala/go-mp3#152). With #152 reverted, v0.6.0 gives the v0.4.0 samples, and the v0.6.0 samples match ffmpeg within 2.8e-6. The mixed-block file decodes (tphakala/go-mp3#121). The CLI notes change only for the mixed-block file.
- MP3 in blocks: `TestDecodeMP3InBlocksGivesTheSamplesOfOneDecoder` and `FuzzDecode` compare the bits with those of the loop. These inputs give the same bits with a go-mp3 copy that fills the work memory of each block decoder with NaN and random bytes before each frame: 287 LAME files (8 to 48 kHz, 8 to 320 kbit/s, CBR, ABR and VBR, 239 of them in blocks) and 4,469 random streams, also damaged ones (1,699 in blocks). The other files have 8 kHz or so little main data that 10 frames do not fill the reservoir. Without the check for intensity stereo, private bits or 8 kHz, random streams give other samples.
- The TLA+ model `docs/tla/DecodeOgg.tla` found the rate 0 case and listed the library promises that the loop needs (ADR 0007).

## Consequences

- The ID3v1 cut is a workaround for go-mp3 (tphakala/go-mp3#113). Remove it when go-mp3 keeps the last frame.
- The recover is a guard against panics in third-party decoders. Keep it while a decoder library can panic on bad input; go-mp3 v0.6.0, oggvorbis v1.0.6 and mewkiz/flac have no promise that they do not.
- After an update of go-mp3, compare its state with the list above and run `FuzzDecode`.
- A damaged MP3 whose first bad frame is late costs the work of both ways.
- An MP3 with an Info frame from an encoder other than LAME, Lavf or Lavc keeps its delay.

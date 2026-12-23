# 2. Read MIDI with an own reader that follows gomidi

Status: accepted, 2026-12-03. The own reader replaced `smf.ReadFrom` the same day. On 2026-12-04 it took over the repairs of `checkTracks` (issue #1).

## Context

FromMIDI used `smf.ReadFrom` of gitlab.com/gomidi/midi/v2 v2.3.24. FuzzFromMIDI and the 17,243 Lakh MIDI clean_midi files found these faults:

1. It allocates the length that a meta or sysex event claims before it reads the data: 3.9 GB for a 31-byte fuzz input, more than 3 GB for 4 Lakh files.
2. It fails when the file ends inside a track chunk (22 Lakh files).
3. It drops a channel event that uses running status after a meta or sysex event. The SMF 1.0 spec says that such events cancel running status, but many files keep it, for example karaoke files with lyric events, and most players accept it. 120 Lakh files do this. Their notes did not end until the end of the track.
4. It panics on some headers, for example SMPTE time with no tracks, or a cut division.
5. `smf.TimeAt` wraps after 2^32 ticks, so later notes got negative lengths.
6. A tempo event with no data gives an infinite tempo, and `smf.TimeAt` then gives times near -2^63 ns.
7. It counts track chunks in an int16. The 32,769th track chunk gets track -32,768, and gomidi panics at its first event. From the 65,537th chunk on, the count wraps to track 0 and up, so the notes go to an earlier track.

## Decision

- `readSMF` reads the file with no gomidi and no allocation for each event. It repairs these faults of gomidi:
  - it stops before a meta or sysex event that claims more bytes than the file has left, and keeps the notes before it;
  - a track chunk that the end of the file cuts short ends at the end of the file; a delta time that the end of the file cuts is dropped, also when it starts inside a track chunk and runs past its end;
  - a channel event that uses running status after a meta or sysex event gets the last status byte of its track;
  - it counts track chunks in an int, so that the count does not wrap. An event after the 32,768th track chunk is an error, as in gomidi before its count wraps.
- `readSMF` follows Standard MIDI Files 1.0 (MIDI Manufacturers Association, 1996) and keeps these gomidi rules, so that the notes and errors stay the same:
  - running status goes on across tracks; a status byte F1 to FE is a data byte under running status;
  - with no status, a data byte and the byte after it are skipped;
  - a track ignores the events after its end-of-track event, but its tempo events still count, from tick 0;
  - the end of the file is an error only inside a track chunk, or inside the length of a track chunk header when the length bytes before it are not all 0; an event can pass the end of its chunk, and the next chunk starts after it;
  - a header with 1 byte of its division gets a zero byte; a division of 0 is 960 ticks per quarter note;
  - the tempo of an event with too little data is read with zeros after the data;
  - tick times wrap to 32 bits, as `MetricTicks.Duration` does;
  - a tempo segment of 2^63 ns or more, as at 0 bpm, is -2^63 ns, as gomidi gives on amd64. The Go spec (Conversions) leaves this conversion to the platform: 386 gives 0 and arm64 saturates. `readSMF` gives the amd64 result on every platform;
  - a delta time of more than 4 bytes is read to its last byte and wraps to 32 bits.
- Tempo events sort by tick with a stable sort, so at equal ticks the later event in the file wins. gomidi uses `sort.Sort`, which is not stable: with 13 or more tempo events its order at equal ticks depends on the sort. On 300 random files with tempo events in 2 tracks, the stable order matched mido in 300 files and the gomidi order in 75. The 17,256 Lakh files give the same notes with both (`TestFromMIDILaterTempoAtTheSameTickWins`).
- FromMIDI refuses a track longer than 2^32 ticks, and event times that are negative, go back or pass 24 h.
- SMPTE time is not supported: 1 of the 17,243 Lakh files uses it.
- A note on with velocity 0 is a note off. A note with no note off ends at the end of its track.
- When notes overlap, the highest note sounds; at equal keys, the later start (the skyline rule, Uitdenbogerd and Zobel, ACM Multimedia 1998).
- Event times are rounded to whole ms. A part that rounds to 0 ms is dropped, so that a grace note does not cut the note around it in two. A file with only such notes gives an error.

## Evidence

- Repairs in `readSMF` (2026-12-04): all 17,256 Lakh files give the same notes and errors as `readSMF(checkTracks(b))`. `FuzzReadSMF` and `FuzzFromMIDI` pass 60 s each; the fuzzer found 1 difference (a cut delta time), now a seed.
- Delta time past its chunk (2026-12-23, issue #17): the fuzzer found files whose last delta time starts inside a track chunk and runs past its end to the end of the file. `readSMF` returned an error; gomidi on `checkTracks(b)` dropped the delta and returned none. Raw gomidi also fails on that file, as in fault 2. The SMF 1.0 spec says nothing about an event past its chunk. Other readers differ, on 8 test files (2026-12-23): midly in its default mode (source traced) and libsmf (source) stop the track and keep its events; mido 1.3.3 raises EOFError; FluidSynth 2.4.8 rejects the whole file; midifile (138dbf0) returns false from `read` but keeps the events before the cut; midly with `strict` fails. `readSMF` now drops the delta, as for a cut chunk. The fuzzer then found a fault in the model: when the dropped delta passed the chunk end, `checkTracks` gave the track a length of -1 (0xFFFFFFFF). The model now ends the file after that track. All 17,256 Lakh files give the same notes as before. `FuzzReadSMF` (156,482 inputs) and `FuzzFromMIDI` (463,424 inputs) pass 60 s each. Tests: `TestFromMIDIDeltaCutPastItsChunkKeepsTheNotes`, 3 seeds, and `TestReadSMFAgreesWithGomidiAtEveryChunkLengthAndCut`, which compares the readers on 25,080 cases: every declared length of both chunks of a 2-track file, cut at every byte. It fails when either fix is undone.
- Delta times of more than 4 bytes (2026-12-23): SMF 1.0 allows at most 0x0FFFFFFF, a rule for writers; it gives no rule for a reader. `readSMF` and gomidi read all bytes and wrap to 32 bits: 5 bytes for 2^32 give 0, and 5 bytes for 480 with zero padding give 480. Other readers differ: FluidSynth 2.4.8 rejects the file, and libsmf and midly with `strict` fail (source); mido 1.3.3 keeps the full value; midifile reads up to 5 bytes, and its `int` tick sum wraps 2^32 to 0 as `readSMF` does; midly by default reads 4 bytes and takes the next byte as the next field (source). In a test file with 480 ticks per quarter note at 120 bpm, a delta of 2^28 ticks passes 24 h, and FromMIDI refuses it.
- Int width (2026-12-23): on a 32-bit platform (GOARCH=386), `readSMF` read a chunk length of 2^31 or more as a negative int. A chunk that is not MTrk with the length 0xFFFFFFF8 made FromMIDI loop forever, and 0x80000000 made it panic. `readSMF` now compares the length with the bytes left as an int64. `checkTracks` had the same fault and now caps the length. The int16 track count let 65,537 empty track chunks wrap the count, so that a note in the next chunk played as track 1. `checkTracks` does not model the count: a file with 65,537 track chunks has at least 524,310 bytes, and `FuzzReadSMF` makes much smaller files. All 17,256 Lakh files give the same notes and errors as before. `FuzzReadSMF` passes 60 s (116,489 inputs). Tests: `TestFromMIDIChunkLengthOf2To31OrMoreEndsAtTheFileEnd`, `TestFromMIDITrackChunkCountDoesNotWrapAt65536`.
- Tempo of 0 bpm on 32-bit (2026-12-23): on 386, the time after a tempo event with no data did not move on, and FromMIDI played the notes after it (`TestFromMIDITempoWithNoDataIsAnError`). On a platform other than amd64, gomidi gives the platform result for such a time, so `FuzzReadSMF` skips that time there; a seed covers it. On 386 the fuzzer found that difference in 1 s. `FuzzReadSMF` passes 60 s on amd64 (169,646 inputs) and on 386 (546,057 inputs, no coverage guidance); `FuzzFromMIDI` passes 60 s (320,721 inputs). All 17,256 Lakh files give the same notes and errors as before, with a 386 build too.
- Own reader against gomidi (2026-12-03): `FuzzReadSMF` gives the same bytes to both and compares the errors, notes, track names and note times. 240 s, about 590,000 runs, no difference after one fix. All 17,228 Lakh files that play give the same notes. FromMIDI per Lakh file: 11.9 ms to 2.0 ms; allocations -99.8%.

- Lakh, old against new build on all files: 17,230 files give the same notes, 26 failed before and now play (22 cut files, 4 gigabyte allocations), none got worse.
- On the 120 running-status files, 87 of the 88 that mido can read match mido and pretty_midi. The last one differs because pretty_midi reads tempo events from track 0 only.
- Commits 92da2e4, dae3da1, abcf427, 58f651c, 7b00e85, a037535.
- Tests: `TestFromMIDIHugeEventEndsTheFileWithoutAllocating`, `TestFromMIDIFileEndsInsideLastTrackKeepsTheNotes`, `TestFromMIDIRunningStatusGoesOnAfterMeta`, `TestFromMIDIBadHeaderIsAnError`, `TestFromMIDITrackPast2To32TicksIsAnError`, `TestFromMIDITempoWithNoDataIsAnError`, `TestFromMIDIGraceNoteUnder1msDoesNotCutTheNote`, `TestFromMIDIAllNotesUnder1msIsAnError`, `TestFromMIDINoteWithNoNoteOffEndsWithItsTrack`, `TestFromMIDISameKeyStartingLaterOnAnotherChannelStrikesAgain`, `TestFromMIDILowerNoteStartingLaterDoesNotSound`, `FuzzFromMIDI`.

## Consequences

- `readSMF` copies the gomidi rules on purpose. `FuzzReadSMF` keeps gomidi in the tests as the reference.
- `checkTracks` is in `smf_test.go` only. It is the reference for the repairs: `FuzzReadSMF` compares `readSMF(b)` with gomidi on `checkTracks(b)`.
- MIDI references have faults too: mido drops the ticks after an unknown meta event (type 0x79), and pretty_midi reads tempo from track 0 only. Check the bytes before you call a difference a piezotone bug.

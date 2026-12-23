# 3. Find the melody in audio by harmonic summation and Viterbi

Status: accepted, 2026-11 (commits ed61eb2, dff5047; speed 7f8ac15)

## Context

FromPCM must find one melody in a mix, for example a phone ringtone with a backing chord. YIN took the period of the whole mix: notes an octave low, long rests, and a melody moved up by three octaves. The pitch window of 90 ms put scooped notes about 50 ms late and merged repeated notes.

## Decision

Pitch, per 10 ms frame (`hopMS`):

- The frame is the largest power of two up to 100 ms (4096 samples at 44.1 and 48 kHz), Hann window, centered on sample i*hop with zeros at both ends, so that short rests and the MP3 encoder delay keep their timing.
- The FFT size grows with the rate, so the rate must be 1 Hz to 1 MHz (audio files use at most 768 kHz; a WAV header can give 4.29 GHz, and 2^31 Hz took 5 s and gigabytes for 100 samples).
- Real-input FFT: the frame is packed into n/2 complex values, one FFT of that size, then split (Numerical Recipes, 3rd ed., section 12.3.2). The twiddle table of size n/2 serves the FFT of size n/2 with a double step.
- Salience (Salamon and Gomez, IEEE TASLP 20(6), 2012; harmonic summation, Klapuri, ISMIR 2006): each local maximum within 40 dB of the highest peak is a partial. Parabolic interpolation on the log magnitude gives its exact frequency and amplitude. It adds to each semitone of which it can be partial h (h = 1 to `partials`), weighted by `partialDecay`^(h-1) and by cos^2 of the distance in semitones, up to one semitone.
- A frame is silent when its RMS over 25 ms is more than `SilenceDB` below the loudest frame. It is unvoiced when the best salience is less than `Voicing` times the mean. A frame with no partial in range has contrast 0, not 0/0.
- Viterbi over each run of voiced frames: the path with the largest summed log salience minus `jumpCostPerSemitone` per semitone of change. The back pointers are uint8: there are at most 127 candidates.
- A median of 5 frames removes one-frame glitches. A segment shorter than `MinNoteMS` joins the segment before it. A short note at the start joins the next segment; a short rest at the start stays. The frames cover the whole audio: the frame count rounds up, so the melody can end up to 9 ms after the audio.
- Notes stop at MIDI 127 and output semitones only. Quarter tones lower the error in cents but sound wrong.

Note starts, from a short spectrum (the largest power of two up to 25 ms, 23 ms at 44.1 kHz), log(1 + 100|X|/size):

- Onsets: frames where the spectral flux (normalized to 1) is the largest within 30 ms and is more than the mean of the 200 ms around it by `onsetRise` (0.05; peak picking after Bock, Krebs and Schedl, ISMIR 2012). Attacks are onsets more than that mean by `attackRise` (0.15). Each bin rises from the largest of the 3 bins around it in the frame before (SuperFlux, Bock and Widmer, DAFx 2013), so vibrato and a slur that move a partial by one bin give no onset.
- `joinVibrato`: a pitched step of `vibratoMS` (100 ms) or less, 1 semitone from equal pitched steps on both sides, joins them as one note of their pitch. Then a pitched step shorter than `vibratoMS`, 1 semitone or less from the note before it, joins that note, and the note takes the median pitch of its frames (the hysteresis of SiPTH, Molina et al., IEEE/ACM TASLP 23(2), 2015). A step that starts within 2 frames of an onset stays a note. Vibrato and glides at a semitone border then stay one note.
- `splitRepeats`: a note starts again where the rise at its first 6 partials, minus the rise between them, sums to more than `splitRise`. A drum hit lifts both, so it does not split a note.
- `absorbScoops`: a pitched note of `scoopMS` or less joins the next note when that note is pitched, at least twice as long and within 2 semitones (the attack state of the pYIN note model in Tony, Mauch et al., TENOR 2015).
- `snapStarts`: a note start moves back to the nearest attack up to `snapBackMS` before it (the nearest onset when the note repeats the pitch before: `splitRepeats` found its attack), when the note before stays at least `MinNoteMS` long (a rest at least one frame). Scoops and slow attacks make a note late, never early, so a start never moves later.
- `fixSpikes`: a note 12 or more semitones above both pitched neighbors, and exactly 12, 19 or 24 above one of them, gets the pitch of that neighbor. It is the 2nd, 3rd or 4th partial of the neighbor taken as a note.
- `dropNoiseNotes`: a note 12 or more semitones from the median of up to 2 pitched notes on each side becomes a rest when its spectral flatness is 6 dB or more above theirs, or its level 3 dB or more below theirs. Such a note comes from an "s", another consonant or a breath. The flatness is the geometric mean of the power over its arithmetic mean, at least -60 dB, the value of a pure tone (Johnston, IEEE JSAC 6(2), 1988). The test is relative: a plain square wave aliases into many lines, so each of its notes has a high flatness.

Drums (`PCMOptions.Drums`):

- A harmonic and percussive split by median filtering (Fitzgerald, DAFx 2010) over 17 frames or 17 bins, with a soft mask of margin 3 and power 2. The medians run on the log spectrum: log1p is monotonic, so the median of the log is the log of the median.
- The flux of the percussive part is peak-picked as in `librosa.onset.onset_detect`: pre_max 30 ms, pre_avg and post_avg 100 ms, delta 0.07 after normalization, wait 30 ms. As in `librosa.util.peak_pick`, the next hit must come more than the wait after the last one (n - previous_n > wait).
- A hit inside a held note, more than 80 ms after its start and 60 ms before its end, strikes the note again after `drumStrikeGapMS` of silence. A hit in a rest becomes a `drumTickMS` tick at `TickMIDI`. Short drum blips follow Shiru, "PC Speaker To Eleven" (2019). A blind test preferred this for a ringtone with sparse drums.

## Evidence

- Benchmark (7 songs rendered from MIDI, mir_eval note F-measure): 0.62 to 0.75 with the lead on top, 0.31 to 0.38 in dense mixes (dff5047).
- Each rule off, one at a time (2026-12-03): without `fixSpikes` the real ringtone gets a 680 ms note 19 semitones too high; without the median a 280 ms rest in the ringtone goes; without `absorbScoops` vocadito drops by 0.03; without `splitRepeats` the benchmark drops by 0.01.
- Rejected (2026-12-02, vocadito tuning half): no start snap (benchmark 0.75 to 0.63), snap 40 ms (0.64), scoop join 120 ms, a pitch median of 9.
- Speed (7f8ac15): the benchmark (26 s at 44.1 kHz) in 0.28 s, 0.64 s with drums.
- Frames are independent, so the spectrum of each frame and the short spectra run in blocks of 64 frames on GOMAXPROCS goroutines. Each worker has its own FFT buffers; the voiced count and the best contrast are joined after the workers, so the notes are the same bits (96 reference files, with and without drums). On a 4-core, 8-thread laptop: BenchmarkFromPCM 336 ms to 152 ms, 541 ms to 365 ms with drums (benchstat, n = 10, p < 0.001). CPU time for 20 runs: 6.9 s to 10.6 s with 8 threads, 7.3 s with 2 threads.
- Drum wait rule (2026-12-22, blind test, 0 to 100): the rule of librosa (more than 30 ms) and the old rule (30 ms or more) rated 0 and 0 (a hidden copy of the old clip 8) on Greensleeves (pop mix), 39 and 24 (copy 13) on Amazing Grace (dense mix). On solo singing all clips rated 0. On these files, drums off rated 85 and 90: `-drums` is for sparse drums, as the CLI help says. The rule does not change the real ringtone.
- Noise notes (2026-12-23): on vocadito, main made 37 notes 12 or more semitones from both pitched neighbors on 15 of 40 files; the human notes have none. The buzzer plays them at 7 to 13 kHz. At these notes, the flatness was 7.5 to 20 dB above the notes around them, or the level 6 to 17 dB below. With `dropNoiseNotes`: 0 such notes; vocadito note F 0.4901 to 0.4924 on the odd half and 0.5019 to 0.5107 on the even half; benchmark pop F 0.7507 to 0.7825, dense F 0.3764 to 0.3850. The real ringtone does not change. The test tune of the golden tests loses a false note in its 200 ms rest.
- Rejected for noise notes (2026-12-23): the interval rule alone (dense F 0.3764 to 0.3516; 5.2% of the notes of 17,228 Lakh melodies are 12 or more semitones from the median of their neighbors); an absolute flatness limit of -33 dB (a plain square melody measures -20 to -25 dB at each note); a note 2 octaves away dropped at any level (it drops loud tonal notes; 0.9% of the Lakh melody notes); a shortest note of 100 ms as in Tony (vocadito F 0.4960 to 0.4803).
- Vibrato join (2026-12-23): vocadito note F 0.4924 to 0.5212 on the odd half and 0.5107 to 0.5528 on the even half; notes 2585 to 2261; benchmark pop F 0.7825 and dense F 0.3850 do not change. The golden outputs do not change.
- Rejected for vibrato (2026-12-23, without `dropNoiseNotes`, vocadito odd half, pop F, dense F; base 0.4901, 0.7507, 0.3764): the A-B-A join alone (0.5084, 0.7473, 0.3764); the hysteresis alone (0.5055, 0.7507, 0.3695); both without the attack check (0.5193, 0.7473, 0.3695); a short step to the nearer neighbor in time and pitch, after Yang et al., ICASSP 2017 (0.4953, 0.7458, 0.3739); a hysteresis of 150 or 200 ms (0.5015 and 0.4947 on the odd half).
- Slur starts (2026-12-23): the old flux gave an onset at each pitch move of a sung vibrato (14 in 1.2 s of a synthetic 5.5 Hz vibrato), and `snapStarts` moved slurred note changes of the real ringtone 81 to 93 ms early. With SuperFlux and attacks: vocadito note F 0.5212 to 0.5396 on the odd half and 0.5528 to 0.5721 on the even half; benchmark pop F 0.7825 to 0.7900, dense F 0.3850 to 0.3833. Ringtone note changes more than 40 ms from a pYIN reference of the vocal stem: 5 to 1 from 12 to 18 s (mean 26 to 12 ms), 4 to 5 from 0 to 12 s. At 2 of these 5 the singer ends between two semitones and the reference test fails: the pYIN frames change within 40 ms after the new start, and the old start was 90 to 100 ms early.
- Rejected for slur starts (2026-12-23, with SuperFlux, vocadito odd half and pop F): a level rise of 1 dB at the attack (0.5370, 0.7555); a snap of at most 60 ms from inside a note of another pitch (0.5279, 0.7726); attacks only after a note of another pitch (0.5294, 0.7900); attacks at 0.25 (0.5435, 0.7886, and a new note change 110 ms early on the ringtone); no snap (0.5497, 0.6631).
- Tests: `pitch_test.go`, `spectrum_test.go`, `salience_test.go`, `notes_test.go`, `drums_test.go`, `BenchmarkFromPCM`, the golden tests.

## Consequences

- It does not work for music in which no one voice is clearly the loudest.
- A fast run of semitone steps shorter than 100 ms with no onset joins into one note (`joinVibrato`). No test set here has such a passage.
- FromPCM keeps the salience grid (float64) and the short spectrum (float32) for the whole input. It cannot stream: the TLA+ spec `Stream` shows that 5 stages need values of the whole input or of a whole voiced run (ADR 0007). On 29 min at 44.1 kHz the CLI peaks at 1.04 GiB.
- FromPCM uses up to GOMAXPROCS threads. A caller that wants less CPU time sets GOMAXPROCS: with 2, the CPU time grows 4% and the wall time drops 38%.
- A change to a rule needs the local `melody-check` skill (benchmark and a real file) and, for a change people hear, a blind listening test.

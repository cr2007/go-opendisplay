# Audio to buzzer tones: research

Date: 2026-11-23. Scope: turn audio into buzzer steps for firmware 2.x (opcode 0x0077).
Read only. No device was used. No Go code was changed. Extends `docs/research.md` sections 3, 5 and 6.

Status key: **verified** (read in source or spec, or a command output), **unverified** (secondary source
or estimate), **contradicted** (two sources disagree; both cited), **not found** (search found nothing;
places searched are listed).

Access date for all web sources: 2026-11-23.

Repo paths are relative to the go-opendisplay root. `FW:` means the firmware 2.x clone
(`Firmware/src/...`, read only).

## 1. Buzzer playable spec

| Item | Value | Status | Source |
|---|---|---|---|
| Frequency table | `round(100 * 13.75 * 2^(idx/24))` centi-Hz, 256 entries, index 0 = rest | verified | FW: `buzzer_control.cpp:19-26`; `docs/research.md:435-450` |
| Playable index window | 117 (403.48 Hz) to 234 (11 839.82 Hz) | verified | FW: `buzzer_control.cpp:13-14, 65-78` (static_assert at 91-92) |
| Out-of-window index | Folded by octaves (+24 or -24) | verified | FW: `buzzer_control.cpp:82-97` |
| Step size | 1 index = 1/24 octave = 50 cents | verified (arithmetic from the formula above) | derived |
| Time unit | 5 ms per duration unit | verified | FW: `buzzer_control.cpp:15, 181` |
| Duration per step | 1 to 255 units (5 to 1275 ms). 0 is a no-op step. | verified | FW: `buzzer_control.cpp:181, 199-202` |
| Max play time (total) | 30 000 ms. Playback stops at the cap. | verified | FW: `buzzer_control.cpp:17, 168-171`. The comments at lines 145 and 167 say "5 s". This is **contradicted** by the constant. |
| Gap between patterns | 20 ms. No gap between repeats. | verified | FW: `buzzer_control.cpp:16, 207-223` |
| Repeats | `outer_repeats` 1 to 255 (0 means 1) | verified | FW: `buzzer_control.cpp:298-301`. No infinite repeat. |
| Max steps per frame, plaintext | 126 for one pattern if the handler limit of 256 payload bytes applies. 125 if the 254-byte plaintext queue limit applies. | **contradicted** with `docs/research.md:5.4` (which says 126 only). Queue interaction not resolved. | FW: `buzzer_control.cpp:132, 330-334` (len above 256 gives NACK 0x05). `command_queue.h:66` (queue size 256). Arithmetic: payload = 4 + 2n bytes for one pattern. |
| Max steps per frame, plaintext, Go client | 119 (client caps the frame at 244 bytes) | verified (arithmetic) | `cmd/opendisplay/buzz.go:135-157` (checkBuzzer). `protocol/protocol.go:80` (DefaultMaxFrame = 244). |
| Max steps per frame, sealed (encrypted) | 104 | verified | `cmd/opendisplay/buzz.go:150` (EnvelopeOverhead - 2 = 29). `protocol/protocol.go:82` (EnvelopeOverhead = 31). `docs/research.md:5.9`. |
| Max patterns | Up to 253 empty patterns in 256 bytes. The field is a u8. | verified | FW: `buzzer_control.cpp:302`; `docs/research.md:5.4` |
| Monophonic | Yes. One tone at a time. | verified | FW: `buzzer_hw.cpp:22` (one tone start per drive pin); `docs/research.md:5.7` (no DAC, I2S or PCM found) |
| Waveform | Square wave at a fixed duty (50 percent default) | verified | `docs/research.md:5.6-5.7`; FW: `buzzer_hw.cpp:26-28` |
| Rest | Index 0. Enable stays on for the step time. | verified | FW: `buzzer_control.cpp:192-202` |
| Go payload type | `payload.BuzzerActivateConfig{Patterns, OuterRepeats}` | verified | `payload/buzzer.go:96-123` |
| Go note name parser | Octave -1 to 10, index = 6 + 24*oct + 2*semi (+1 for quarter tone) | verified | `payload/buzzer.go:18-19, 58-88` |

Note on the Go helpers. `payload.HzToIndex` clamps to 1 to 255 (`payload/buzzer.go:30-36`). It does not clamp to the
playable window 117 to 234. The firmware folds, so the result still plays. The client does not fold. Tests
should check the folded pitch.

## 2. MIDI

### 2.1 Library

| Item | Value | Status | Source |
|---|---|---|---|
| Module | `github.com/gomidi/midi/v2`, package `smf` | verified | Go proxy `v2.3.23` (2026-02-24). Zip read at `v2/smf/`. |
| Licence | MIT | verified | `gh api repos/gomidi/midi` and `smf/doc.go:1-4` (copyright and MIT header) |
| Archived | No | verified | `gh api` (`docs/research.md:6`) |
| Read API | `smf.ReadFile`, `smf.ReadFrom`, `smf.ReadTracks`, `smf.ReadTracksFrom` | verified | `smf/reader.go:20, 48`; `smf/track.go:124, 141` |
| Note on and off with timing | `TracksReader.Do(func(TrackEvent))` gives `AbsTicks` and `AbsMicroSeconds` per event. `Message.GetNoteStart` (velocity above 0), `GetNoteOff`, `GetNoteOn`, `GetChannel` extract the note. | verified | `smf/track.go:164-170, 292-322`; `smf/message.go:83-103`; `smf/doc.go` |
| Tempo | `SMF.TimeAt(absTicks)` converts ticks to microseconds with tempo changes. | verified | `smf/smf.go:237-240`; `smf/tempochanges.go` |
| Time format | Only `MetricTicks` is supported in `ReadTracks`. SMPTE is refused. | verified | `smf/track.go:134-135, 152-153` |
| Velocity 0 as note off | `GetNoteOff` is the documented path. The exact rule in `midi.Message.GetNoteOff` was not read. | unverified | `smf/message.go:97-101` (delegates to `midi.Message`) |

Conclusion: `gomidi/midi/v2/smf` can read note on and note off events with tick and microsecond timing.
Use `ReadTracks` with `MetricTicks`, and handle velocity 0 as note off in the mapping code (test it).

### 2.2 Mapping rules (proposed)

| Step | Rule | Status |
|---|---|---|
| 1. Track or channel | Pick one track or one channel by index. Default: the track with the most note events. | proposed |
| 2. Overlap | Keep the highest pitch when notes overlap (skyline). One voice only. | proposed. Monophonic hardware makes this necessary (`docs/research.md:5.7`). |
| 3. Time grid | Quantize start and end to 5 ms (`durationUnitMS`, `payload/buzzer.go:19`). | proposed. The grid comes from the firmware unit (`buzzer_control.cpp:15`). |
| 4. Pitch | Frequency = 440 * 2^((midi - 69) / 12). Map to the nearest index with `payload.HzToIndex`, then fold into 117 to 234. | proposed. Formula checked: MIDI 68 = 415.30 Hz (index 118), MIDI 126 = 11 839.82 Hz (index 234). |
| 5. Range clamp | Playable MIDI notes: 68 to 126 (whole semitones). Notes outside the window fold by one octave (12 semitones). Rests are index 0. | derived from section 1. Verified arithmetic. |
| 6. Gaps | Silence between notes is a step with index 0. | proposed |
| 7. Length cap | Each play must stay under 30 000 ms (`buzzer_control.cpp:17`). | verified limit |
| 8. Frame split | Split the step list into commands of at most 104 steps (sealed) or 119 steps (plaintext, Go client). Each command is one `0x0077` write. | derived from section 1 |
| 9. Stop rule | A new command preempts the playing one (`buzzer_control.cpp:336`: "Preempt any melody already playing"). Gaps between commands are not controlled. | verified (preempt). Gap time between commands is **unverified** and must be measured on a device. |

### 2.3 Other MIDI findings

- Not found: a Go MIDI to tone converter. Searched on 2026-11-23: `gh search repos "midi buzzer language:go"`
  (zero results). No other search was run for this item.

## 3. WAV and MP3 decoders (pure Go, no cgo)

Each row was checked with `gh api repos/<owner>/<repo>` (archived, pushed, licence, latest release) and the
Go proxy (`proxy.golang.org/<module>/@latest`). The cgo check was a grep for `import "C"` in the module zip.
"No `import "C"`" means the grep found none. It does not prove a build has no cgo at runtime.

| Module | What it is | Licence | Latest release (proxy) | Last push | Archived | cgo | Wraps | Status |
|---|---|---|---|---|---|---|---|---|
| `github.com/gopxl/beep/v2` v2.1.1 | Audio library. Has `wav`, `mp3`, `vorbis`, `flac` decoders. | MIT (gh) | v2.1.1, 2025-01-05 | 2025-07-16 | no | none found | `wav` uses only `encoding/binary` and beep. `mp3` uses `hajimehoshi/go-mp3` v0.3.4. `vorbis` uses `jfreymuth/oggvorbis`. `flac` uses `mewkiz/flac` (go.mod). | verified (source at `mp3/decode.go:8`, `wav/decode.go` imports, `go.mod`) |
| `github.com/hajimehoshi/ebiten/v2` v2.10.6 | Game engine. Its `audio/mp3` and `audio/wav` are decoders. | Apache-2.0 (gh) | v2.10.6, 2026-11-03 | 2026-11-22 | no | not checked for the whole engine | `audio/mp3/decode.go:25` imports `github.com/hajimehoshi/go-mp3`. `audio/wav/decode.go` imports only ebiten internals (no third-party WAV code). | verified (imports). Engine cgo on each OS not checked (oto backend). |
| `github.com/youpy/go-wav` v0.3.2 | WAV reader and writer | ISC (gh) | v0.3.2, 2022-02-22 | 2025-05-22 | no | none found | `reader.go` imports `github.com/youpy/go-riff` and `github.com/zaf/g711` | verified. Note: `go-riff` last push 2022-01-13 (stale). |
| `github.com/hajimehoshi/go-mp3` v0.3.4 | MP3 decoder (pure Go) | Apache-2.0 | v0.3.4, 2022-11-02 | 2023-04-02 | **yes** | none found | Own code | verified. Archived, so no fixes. |
| `github.com/tphakala/go-mp3` v0.4.0 | MP3 decoder and encoder, MPEG-1/2/2.5 Layer III | MIT (gh) | v0.4.0, 2026-11-13 (proxy). Release 2026-11-15 (gh). | 2026-11-15 | no | none found | Own code (description: "Pure-Go ... no cgo") | verified (proxy, gh, zip grep). Fork status and go.mod deps not checked. |
| `github.com/mycophonic/saprobe-mp3` v0.1.0 | MP3 streaming decoder, LAME gapless. No encoder. | Apache-2.0 (gh) | v0.1.0, 2026-02-17 (proxy) | 2026-11-23 | no | none found | Own code | verified. Young project (v0.1.0). |
| `github.com/yatagai-mm/byrd` v0.2.1 | "Memory-friendly" MP3 decoder | MIT (gh) | v0.2.1, 2026-09-05 | 2026-09-06 | no | none found | Own code | verified. Young project, one release line, not reviewed in depth. |
| `github.com/tosone/minimp3` v1.1.0 | MP3 decoder via minimp3 C | MIT | v1.1.0, 2026-10-06 | 2026-10-10 | no | **yes** (`decode.go` imports `C`) | minimp3 (C) | verified (from `docs/research.md` section 6). Excluded by the no-cgo rule. |

More WAV candidates, checked and not used:

| Module | Licence | Last push | Archived | cgo | Status |
|---|---|---|---|---|---|
| `github.com/unixpickle/wav` (proxy pseudo-version 2019-05-25) | BSD-2-Clause | 2019-05-25 | no | none found | verified. Stale (no push for over 2 years). |
| `github.com/djfritz/wav` (pseudo-version 2026-08-12, no tags, no releases) | BSD-2-Clause | 2026-08-12 | no | **yes**: `wav.go` contains `import "C"` and imports `unsafe` | verified. Excluded by the no-cgo rule. |
| `github.com/mewkiz/flac` v1.0.14 | Unlicense | 2026-08-19 | no | not checked | FLAC only. Not a WAV decoder. verified (gh, proxy). |
| `github.com/go-audio/wav` and `github.com/go-audio/audio` | Apache-2.0 | 2024-10-28 and 2024-05-22 | **yes** | none found | verified (gh). Archived. Listed in `docs/research.md` section 6. |

Not found: a pure Go WAV decoder that is both maintained (push within 2 years) and not archived, with its
own code and no third-party WAV parser. The candidates above are archived, stale, or use cgo, or depend on a
stale helper (`github.com/youpy/go-riff`, pushed 2022-01-13). The Go standard library has `encoding/binary`
and `io`, which are enough for a 16-bit PCM WAV reader in about 150 lines (estimate, unverified).

Searched on 2026-11-23: proxy and gh for the module names above, `gh search repos "mp3 decoder language:go"`,
and `gh search repos "wav decoder language:go"`. The second search returned the candidates in this table
and others that were not checked in full.

## 4. Pitch tracking for monophonic audio (YIN and pYIN)

### 4.1 Algorithm source

- de Cheveigné and Kawahara, "YIN, a fundamental frequency estimator for speech and music", *JASA* 111(4),
  pp. 1917-1930, 2002. DOI 10.1121/1.1458024. PDF: `https://cagnazzo.wp.imt.fr/files/2013/05/2002_JASA_YIN.pdf`.
  Status: **verified** (text extracted with `pdftotext` from the PDF, sections "Step 1" to "Step 6").
- The six steps, from the paper: (1) autocorrelation, (2) difference function, (3) cumulative mean normalized
  difference, (4) absolute threshold, (5) parabolic interpolation, (6) best local estimate.
  Verified in the paper text. The paper uses a threshold of 0.1 for its statistics ("A value of 0.1 was used
  for the statistics reported here").
- Mauch and Dixon, "pYIN: A Fundamental Frequency Estimator Using Probabilistic Threshold Distributions",
  ICASSP 2014, DOI 10.1109/ICASSP.2014.6853678. Status: **verified** (search result from QMUL repository,
  2026-11-23). It adds a probability distribution over the threshold and an HMM (Viterbi) smoother.
  Its full text was not read.

### 4.2 Go implementations

| Module | Licence | Last push | Archived | Status |
|---|---|---|---|---|
| `github.com/xeonel2/yingo` (pseudo-version 2016-04-22) | **none** (API returns no licence) | pushed 2016-04-22 (gh). Updated 2016-09-23 (gh, `updated_at`). The research table in `docs/research.md` uses the push date. | no | verified. Implements YIN (`docs/research.md` section 6, `yingo.go`). No licence, so reuse needs the author's permission. Unmaintained since 2016. |
| pYIN in Go | - | - | - | **not found**. `gh search repos "pyin language:go"` returned unrelated repositories only (2026-11-23). |
| Other YIN in Go | - | - | - | **not found** beyond `yingo`. `gh search repos "pitch detection yin language:go"` returned `yingo` and no other library. |

Conclusion: no maintained, licensed Go pitch tracker was found. Write a YIN in the standard library.

### 4.3 Code size estimate (YIN, standard library only)

Estimate, **unverified**. Parts: difference function (about 20 lines), cumulative mean normalization (about
15 lines), absolute threshold search (about 20 lines), parabolic interpolation (about 15 lines), frame loop,
windowing and hop (about 60 lines), tests (about 80 lines). Total: about 200 to 250 lines. The YIN steps
are verified in section 4.1. The line count is not.

### 4.4 Polyphonic audio

Polyphonic audio needs melody extraction, which is a harder task than monophonic pitch tracking.
Source: Salamon and Gómez, "Melody Extraction from Polyphonic Music Signals Using Pitch Contour
Characteristics", *IEEE TASLP* 20(6), 2012, DOI 10.1109/TASL.2012.2188515. Status: **verified** (title,
authors, DOI from the search result, 2026-11-23). The paper builds pitch contours from candidates and
selects the melody contour.

Decision: this project supports monophonic WAV and MP3 only. For polyphonic input, use MIDI, or require the
user to pick a melody track.

## 5. Acceptance metrics

### 5.1 Note level (MIDI and transcribed audio)

Definitions from `mir_eval` (MIT, `github.com/craffel/mir_eval`, pushed 2026-11-12). Source read:
`mir_eval/transcription.py` at HEAD, fetched 2026-11-23 with `gh api`.

- Onset tolerance default: 0.05 s (50 ms) (`transcription.py:335`, docs at line 283 and 384). **verified**.
- Pitch tolerance default: 50 cents (`transcription.py:336`). **verified**.
- Offset rule: `max(0.2 * ref_duration, 0.05 s)` (`transcription.py:171-172, 237`). **verified**.
- Precision, recall and F-measure are over matched note pairs (`transcription.py:87-99`). **verified**.
- The MIREX definitions were not read. The `mir_eval` source is the reference used here. **unverified**
  against MIREX.

Our metrics:

| Metric | Definition | Target (proposed) |
|---|---|---|
| Note precision | matched / estimated notes | at least 0.90 on a 30 s test set |
| Note recall | matched / reference notes | at least 0.85 |
| Note F-measure | harmonic mean of the two | at least 0.87 |
| Onset | 50 ms (mir_eval default) | keep the default |
| Pitch | 50 cents (mir_eval default) | keep the default. The buzzer step is 50 cents, so a match means the nearest index. |

Targets are proposed, not sourced.

### 5.2 Pitch track (WAV, MP3)

- Gross pitch error: share of frames with a pitch error above 50 cents (proposed; not sourced).
- Voiced and unvoiced decision accuracy (proposed).

### 5.3 Device tuner check

Proposed procedure, not sourced:

1. Play a sweep of all 118 playable indices (117 to 234) in turn, one step each, with a 500 ms duration.
2. Record the output with a microphone at a fixed distance.
3. Estimate the pitch of each note with a reference tuner.
4. Pass when the median error is under 10 cents and no note is off by more than 25 cents.

The buzzer uses a PWM square wave (`docs/research.md:5.7`). Harmonics can move the tuner reading. The
check should use the same tuner each time.

## 6. Recommendation

### 6.1 Shape

- A separate Go module, for example `audio/` with its own `go.mod`. It keeps decoders out of the main module
  (the main module has no decoder today, `go.mod:1-10`).
- Public API output: a note list (`[]Note{MIDI or Hz, Start, Duration}`) and a function that returns
  `[]payload.BuzzerActivateConfig`, one per command. The main module type `payload.BuzzerActivateConfig`
  (`payload/buzzer.go:96`) is the target.
- Pure Go only. No cgo in the audio module.

### 6.2 Phases

| Phase | Input | Work | Exit test |
|---|---|---|---|
| 1 | MIDI (SMF type 0 and 1) | `smf` reader, mapping rules in 2.2, frame split | Unit tests on fixtures: note count, index, 5 ms grid, 30 s cap, 104 and 119 step splits. Device tuner check on a sample melody. |
| 2 | WAV, mono, 16-bit PCM, monophonic | `encoding/binary` reader, YIN (section 4.3), note segmentation | Note F-measure on a labelled set (section 5.1). |
| 3 | MP3, monophonic | Decoder choice (see risk R2) | Same as phase 2, on the MP3 test set. |

### 6.3 Risks

- R1. Length. Each command holds at most 104 steps sealed or 119 steps plain. A 30 s song at 5 ms grid needs
  at least 6 000 units. Measure the gap between commands on a device, since the firmware does not queue them.
  (`buzzer_control.cpp:336` preempts; gap time not measured.)
- R2. MP3 decoder. The candidates are pure Go and not archived: `tphakala/go-mp3` (MIT, 2026), and
  `mycophonic/saprobe-mp3` (Apache-2.0, 2026). Both are young. `hajimehoshi/go-mp3` is pure Go but archived.
  Pick one after a short test on sample files. Do not use `tosone/minimp3` (cgo).
- R3. Licence of `yingo`. No licence. Do not copy its code. Write YIN from the paper.
- R4. Count mismatch in the research. `docs/research.md:5.4` gives 126 steps for one plaintext frame. The
  Go client gives 119 (section 1). Fix the research note or the client, after a device check.
- R5. Timing. The firmware time cap is 30 s (`buzzer_control.cpp:17`). The notes in the comments say 5 s
  (`buzzer_control.cpp:145, 167`). Use the constant.
- R6. Tone quality. A square wave at 50 percent duty is harsh. Measure the perceived result, do not assume it.
- R7. Polyphony. Only one voice plays. Chords lose notes.

## 7. Claims not verified

- The number of lines for YIN in Go (section 4.3). Estimate.
- The gap time between two commands on a device. Not measured.
- The rule that velocity 0 means note off in `midi.Message.GetNoteOff`. Not read.
- The mir_eval onset and pitch defaults match the MIREX definitions. Not read.
- Dependencies of `tphakala/go-mp3`, `mycophonic/saprobe-mp3` and `yatagai-mm/byrd`. Not checked.
- Whether ebiten's audio back end (oto) uses cgo on each OS. Not checked.
- The pYIN full algorithm. Only the abstract-level summary was read.
- A maintained Go MIDI to tone converter. Search found nothing that was checked in full. Status: not found
  in the searches listed in section 2.3.
- Whether the 126 or 125 step limit applies on the device (see R4).

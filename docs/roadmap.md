# Roadmap

Updated on 26 December 2026. This page compares go-opendisplay with
[py-opendisplay](https://github.com/OpenDisplay/py-opendisplay) 8.16.0, the original program.

The first port followed Python 8.2.0 of 21 November 2026. That version already had the commands for firmware 3.x.
They stayed out of the Go program on purpose, because no 3.x display was there to test them. Python then added
more in versions 8.3 to 8.16.

**Pending 3.x** marks each item that waits for the update of the test display to firmware 3.x. The only test display
runs firmware 2.27.1, and firmware 2.x does not have these functions. Without the update, nobody can check the code
on a real display, so the work on these items did not start. Item 6 is the exception: its code is ready, and only
the check on a display is missing.

## Commands: Go against Python

Go has 12 of the 17 Python commands. The other 5 wait for firmware 3.x.

![Overview of the 17 Python commands: Go has 12, and the other 5 wait for firmware 3.x.](img/roadmap.png)

| Command | Go | What is different |
|---|---|---|
| `scan` | yes | no search in the local network (`--lan`) |
| `info` | yes | |
| `upload` | yes | no drive modes (`--mode`, pending 3.x), and no flags for exposure, saturation, shadows, highlights and scan direction |
| `reboot` | yes | |
| `sleep` | yes | one wake time only, no repeated wake cycle (pending 3.x) |
| `export-config`, `backup-config` | yes | each program reads the files of the other one |
| `write-config` | yes | |
| `claim`, `unclaim`, `rotate-key` | yes | the code is ready; the test on a real display is pending 3.x |
| `raw` | yes | |
| `migrate` | **no** | **Pending 3.x**, item 7 |
| `key` | **no** | **Pending 3.x**, item 12 |
| `update` | **no** | **Pending 3.x**, item 13 |
| `setup`, `upgrade` | **no** | **Pending 3.x**, item 14 |

Go also has 8 commands that Python does not have: `buzz`, `volume`, `preview`, `shell`, `serve`, `render-demo`,
`completion` and `version`.

## To do

The order is the plan. "Python lines" is the size of the Python code for the item. It is a hint for the work, not
an estimate.

### 1. Fix first: done

These five items needed no 3.x display. All five are done (26 December 2026).

| # | Item | What changed |
|---|---|---|
| 1 | Read the new names in settings files | Go reads the old and the new names and writes the new ones. `write-config` warns about a name that it does not know. Before, Go lost settings from 19 of 20 test files of Python 8.16.0. Now each of the 19 gives the same bytes in Go and in Python. The other file has no display, and both programs refuse it. |
| 2 | Protect the drive data | `write-config` stops when the write deletes the drive data of the panel. `-keep` copies the data from the display. |
| 3 | `backup-config` | A new command. It never replaces a file. |
| 4 | Read the settings again after a lost part | Go drops a repeated part and reads again, up to 3 times in all. |
| 5 | Compare with Python 8.16.0 | The reference is 8.16.0 and all parity tests pass. The comparison also found a wrong ink order: Go swapped yellow and red on one 4-colour panel (type 0x001D). |

### 2. Firmware 3.x: pending the update of the test display

No item in this table can be finished before the test display runs firmware 3.x.

| # | Item | What it gives | Python lines | Status |
|---|---|---|---|---|
| 6 | Test the finished 3.x work | Sessions, `claim`, `rotate-key` and `unclaim` pass the reference vectors only. | 0 | Code ready. Test: **Pending 3.x** |
| 7 | `migrate` | Adds the drive data of the panel to the settings. It can start from a backup, show the plan first (`--dry-run`) and leave out secrets. The panel data is 48 KB. | 1,660 | **Pending 3.x** |
| 8 | Settings in the form of the firmware | Firmware 3.2 describes the frame layout in the display packet and refuses colour scheme 8. | 550 | **Pending 3.x** (3.2 or later) |
| 9 | Wait for a redraw | A 3.x display does not answer while it redraws, for up to 60 s. Python waits. Go reports a timeout. | 120 | **Pending 3.x** |
| 10 | Drive modes | `upload -mode NAME` uses a mode of the panel, for example more colours or a fast change of one area. | 380 | **Pending 3.x** |
| 11 | The next claim method | Firmware after 3.4.0 replaces the claim that Go has. | not known | **Pending 3.x**, and a firmware release that has the new method |
| 12 | `key export` and `key import` | Moves a key between the Go and the Python program. | 220 | **Pending 3.x** |
| 13 | `update` | Sends new firmware over Bluetooth. A wrong image can stop a display. | 1,450 | **Pending 3.x**, and a second display |
| 14 | `setup` and `upgrade` | One guided run: backup, install, migrate, check the panel, claim. | 1,490 | **Pending 3.x**, and items 7, 12 and 13 |

### 3. Other features

| # | Item | What it gives | Python lines | Status |
|---|---|---|---|---|
| 15 | More `upload` flags | Exposure, saturation, shadows, highlights and scan direction. The library has them; only the flags are missing. | small | Can start now |
| 16 | Sleep cycles | `sleep` with a first time and a repeated wake time (protocol 2.7). | 130 | **Pending 3.x** (3.3.0 or later) |
| 17 | AHT20 sensor values | Go knows the name of the sensor but does not read it. The data has the same format as the SHT40. | small | Can start now |
| 18 | Third-party firmware and locked settings | A clear error when a display takes no settings. | small | Can start now |
| 19 | Local network | Find and use a display over Wi-Fi. The encrypted form needs a TLS library outside the Go standard library. See [research](roadmap-research.md), section 2. | 360 | Needs a display with Wi-Fi on |
| 20 | NFC | Write a link or a text to the NFC tag of the display. See [research](roadmap-research.md), section 3. | 80 | **Pending 3.x**, and a board with NFC (ESP32 firmware has it off) |
| 21 | Landing links | Make and read the OpenDisplay link that names a display. | 150 | Can start now |
| 22 | Update of older boards | Firmware for BG22 and nRF52840 boards through their own boot loaders. See [research](roadmap-research.md), section 4. | 640 | Needs a BG22 or nRF52840 board |

### 4. Speed

| # | Item | Today |
|---|---|---|
| 24 | The slow search (`dbs`) | One core: Go 690 ms, Python 520 ms. All cores: Go 254 ms, Python 184 ms. |

### 5. Tests and upstream

- [ ] Deep sleep timing on a display whose settings allow sleep. See [research](roadmap-research.md), section 6.
- [ ] Firmware 2.x: client and firmware use the same nonce layout in both directions under one key. The fix is a
  direction bit in the firmware (Firmware draft pull request #84). See [research](roadmap-research.md), section 7.

## Done

**Connection**
- [x] Detect a disconnect that the display starts. On Linux, tinygo bluetooth reports only disconnects that this program starts, so the BLE transport watches the BlueZ `Connected` property.
- [x] Reconnect after a dropped link: `shell` and `serve` connect again before the next command. Checked on the display with a reboot that the client did not ask for.
- [x] Research a shorter BLE connection interval. Result: a program without root cannot set it on Linux, and 2.x firmware asks for none. The lever is the firmware. See [roadmap-research.md](roadmap-research.md) section 1.

**Speed**
- [x] Shrink the photo on one processor core (item 23): 16.3 ms before, 2.7 ms now, with AVX2 on amd64. Python needs 18.2 ms. See [ADR 9](adr/0009-image-pipeline-parity.md), item 10f.

**CLI**
- [x] `opendisplay shell`: an interactive prompt that connects once and runs commands on the same link.
- [x] `opendisplay serve`: a background process that holds the link, so other CLI calls reuse it through a Unix socket. A buzz takes 0.1 s through serve and 7 to 13 s with its own connect.
- [x] Several actions in one run: pipe them into `opendisplay shell`, one per line.

**Preview TUI**
- [x] A terminal UI that shows the dithered result before it is sent: `opendisplay preview`.
- [x] Side-by-side comparison of dither modes: four at a time.
- [x] Live controls for fit, rotate, tone, gamut, exposure, saturation and the palette (measured or ideal).
- [x] Send the chosen result to the display from the TUI. Later sends are partial refreshes.

**Buzzer and audio**
- [x] MIDI and one-voice audio (WAV, MP3, FLAC, Ogg Vorbis) to a buzzer melody: moved to [piezotone](https://github.com/cr2007/piezotone).
- [x] Volume: `opendisplay volume -set PERCENT` writes the buzzer duty cycle (`BuzzerConfig.duty_percent`, packet 0x29). 50% is the loudest.
- [x] Volume control in the preview TUI.
- [x] Melodies longer than one frame (104 notes): `buzz` sends several frames. Measured gap at a boundary: 5 to 35 ms.

**Protocol and firmware**
- [x] Partial-update upload flow: `upload -state FILE` and `Device.Update`, through the pipe (0x80). Checked on the display: the firmware accepts a whole-panel partial on this "full frame only" panel. A display without pipe write gets full frames (no 0x76 path yet).
- [x] Firmware 3.0: SEC2 sessions, claim, key rotation and unclaim. Checked against the reference vectors only (no 3.0 device).
- [x] ICC profile conversion of source images: RGB matrix profiles. On 36961 test pixels and 4 profiles (Display P3, Adobe RGB, ProPhoto, Rec. 2020), the output equals LittleCMS 2.19 without optimization (0 pixels differ). Against Pillow 13.0.0 with default flags, at most 1 code value differs, in 1.5 to 2.4 percent of the pixels (max CIEDE2000 1.04).

**Build and test**
- [x] GitHub Actions: tests on Linux amd64 and arm64, Windows and macOS; cross builds for armv7, 386, riscv64 and Windows arm64.
- [x] TinyGo feasibility: which packages build, memory limits, and BLE central support per chip. See [research-tinygo.md](research-tinygo.md).
- [x] Radio timing in the benchmarks from a btmon HCI trace. See [benchmarks.md](benchmarks.md), section "Radio timing (btmon)".

# Roadmap

This list shows the done and the planned features.

**Connection**
- [x] Detect a disconnect that the display starts. On Linux, tinygo bluetooth reports only disconnects that this program starts, so the BLE transport watches the BlueZ `Connected` property.
- [x] Reconnect after a dropped link: `shell` and `serve` connect again before the next command. Checked on the display with a reboot that the client did not ask for.
- [x] Research a shorter BLE connection interval. Result: a program without root cannot set it on Linux, and 2.x firmware asks for none. The lever is the firmware. See [roadmap-research.md](roadmap-research.md) section 1.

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
- [x] Volume: `opendisplay volume -set PERCENT` writes the buzzer duty cycle (`BuzzerConfig.duty_percent`, packet 0x29) and restarts the display. 50% is the loudest.
- [x] Volume control in the preview TUI.
- [x] Melodies longer than one frame (104 notes): `buzz` sends several frames. Measured gap at a boundary: 5 to 35 ms.

**Protocol and firmware**
- [x] Partial-update upload flow: `upload -state FILE` and `Device.Update`, through the pipe (0x80). Checked on the display: the firmware accepts a whole-panel partial on this "full frame only" panel. A display without pipe write gets full frames (no 0x76 path yet).
- [ ] LAN transport (TCP and TLS-PSK). Researched; waits for a display with LAN on. Go `crypto/tls` has no ECDHE-PSK. See [roadmap-research.md](roadmap-research.md) section 2.
- [x] Firmware 3.0: SEC2 sessions, claim, key rotation and unclaim. Checked against the reference vectors only (no 3.0 device).
- [ ] Firmware 3.0: drive modes, migration and setup. Researched; waits for a 3.0 device. See [roadmap-research.md](roadmap-research.md) section 5.
- [ ] Firmware updates (SMP and Silabs OTA). Researched; 2.x ESP32 has no OTA path. See [roadmap-research.md](roadmap-research.md) section 4.
- [ ] NFC endpoint. Researched; no 2.x firmware has it. See [roadmap-research.md](roadmap-research.md) section 3.
- [x] ICC profile conversion of source images: RGB matrix profiles. On 36961 test pixels and 4 profiles (Display P3, Adobe RGB, ProPhoto, Rec. 2020), the output equals LittleCMS 2.19 without optimization (0 pixels differ). Against Pillow 13.0.0 with default flags, at most 1 code value differs, in 1.5 to 2.4 percent of the pixels (max CIEDE2000 1.04).

**Build and test**
- [x] GitHub Actions: tests on Linux amd64 and arm64, Windows and macOS; cross builds for armv7, 386, riscv64 and Windows arm64.
- [x] TinyGo feasibility: which packages build, memory limits, and BLE central support per chip. See [research-tinygo.md](research-tinygo.md).
- [x] Radio timing in the benchmarks from a btmon HCI trace. See [benchmarks.md](benchmarks.md), section "Radio timing (btmon)".
- [ ] Deep sleep timing on a display whose config allows sleep. Test plan in [roadmap-research.md](roadmap-research.md) section 6.

**Upstream**
- [ ] Client and firmware use the same nonce layout in both directions under one key. The fix is a direction bit in the firmware: Firmware draft pull request #84 (issue #169 is the 3.0 wish list). See [roadmap-research.md](roadmap-research.md) section 7.

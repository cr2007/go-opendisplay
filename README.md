# go-opendisplay

A Go port of [py-opendisplay](https://github.com/OpenDisplay/py-opendisplay): a library and a
single static CLI for OpenDisplay e-paper displays over Bluetooth LE.

> [!WARNING]
> This library is experimental. The OpenDisplay firmware still changes while this library is
> written, and a firmware update can change the protocol. Use the latest release of this library,
> and update it often.

## Install

```sh
go install github.com/cr2007/go-opendisplay/cmd/opendisplay@latest
```

The binary has no runtime dependencies. On Linux it uses BlueZ over D-Bus. A build for macOS
needs cgo (the Xcode command line tools). Each
[release](https://github.com/cr2007/go-opendisplay/releases) also has binaries for Linux, macOS and
Windows (amd64 and arm64), with `checksums.txt` and a build provenance attestation. To check a
download: `gh attestation verify <file> --repo cr2007/go-opendisplay`.

## Versions

Each push to `main` that passes CI is a release, so the patch version goes up with each push:
`v0.0.1`, `v0.0.2`, `v0.0.3`. A commit with the trailer `Release-As: 0.1.0` sets a higher version.
The 0.y.z versions have no compatibility promise (the library is experimental).

- `@latest` gives the newest release. `@main` gives the newest commit, also before its release.
- `opendisplay version` prints the version of a binary.
- A version tag never moves. A bad version gets a `retract` line in `go.mod` and a new version.

## Library

```go
// "" finds the only display in range; the key comes from the default key file.
// While other key files exist, that display must have one: else give its address.
// After ErrDisconnected or ErrSessionLost, close dev and call ble.Open again.
dev, _, _ := ble.Open(ctx, "", "")
defer dev.Close()

raw, _ := dev.ReadConfig()
cfg, _ := config.Parse(raw, true)
caps, _ := cfg.Capabilities()

data, _, _ := opendisplay.Prepare(img, opendisplay.Target{
	Width: int(caps.Width), Height: int(caps.Height),
	ColorScheme: int(caps.ColorScheme), Rotation: caps.Rotation, PanelIC: int(caps.PanelICType),
}, opendisplay.PrepareOptions{Fit: imaging.FitContain, Dither: dither.DefaultOptions()})

d := cfg.Displays[0]
_ = dev.Send(opendisplay.Frame{Data: data, Compressed: imaging.Compress(data)},
	opendisplay.UploadOptions{Pipe: d.SupportsPipeWrite(), StreamingDecompress: d.SupportsStreamingDecompression()})

// Set the buzzer volume (1 to 50). The display restarts, so the link closes.
_ = dev.SetBuzzerVolume(cfg, 20)
```

Buttons: with no link, read them from the advert (`ble.Find`). While a link is held, the display
sends no adverts, so poll `ReadMSD`. Feed both to one `advert.PressTracker`: it finds each
press once, also a quick tap that shows only as a release. Its baseline is the first report that
comes twice, so poll or scan at least twice before the first press counts. `PressTrackerFor`
reads the input types from the config: the buttons of an ADC ladder share one count
([ADR 11](docs/adr/0011-device-commands.md) items 10 to 12).

```go
tr := advert.PressTrackerFor(cfg.BinaryInputs)
msd, _ := dev.ReadMSD()
a, _ := advert.Parse(msd)
for _, p := range tr.Feed(a) {
	fmt.Println(p.ButtonID, p.Count)
}
```

| Package | Contents |
|---------|----------|
| `opendisplay` | `Device`: auth, config read/write, upload (direct write and pipe), reboot, sleep, LED, buzzer and its volume, `Prepare`, `CheckExact`, `OpenKeyFile` |
| `protocol` | Wire constants, frame builders, response parsers |
| `transport/ble` | Scan, find (`FindOnly`), connect, `Open` (find, connect and open with the key file), `FindTarget`, `OpenFound` and `OpenWith` (open a scanned display), `Redact` (errors without the address or name) |
| `config` | TLV config parse, serialize, JSON import/export |
| `imaging` | Normalize, rotate, Pillow-exact fit, encoders, 9-bit-window zlib, partial-update helpers |
| `icc` | Read the ICC profile of a PNG or JPEG, convert RGB matrix profiles to sRGB |
| `dither` | Port of epaper-dithering 7.0.1 |
| `palettes` | Measured and ideal palettes per panel |
| `advert` | Advertisement (MSD) parsing, button bytes, `PressTracker`, `BatteryFilter` |
| `payload` | LED, buzzer, firmware version and ident payloads |
| `opendisplaytest` | A fake display for app tests: runs the real `Device.Update` and records the refresh kind, partial rectangle, frames and wire bytes of each upload, with faults per upload. `SetKey` gives it SEC2 encryption (no claim). It refuses what the firmware refuses (wrong size, bad partial rectangle, seq out of the window) when its config has a display |

To turn a MIDI file or a one-voice audio file (WAV, MP3, FLAC, Ogg Vorbis) into a buzzer melody,
use [piezotone](https://github.com/cr2007/piezotone). It is a separate, cgo-free library, so this SDK
keeps its 2 dependencies:

```sh
go install github.com/cr2007/piezotone/cmd/piezotone@latest
opendisplay buzz -melody "$(piezotone song.mid)"
```

## How correctness is checked

- Golden tests against the Python reference, pinned in `tools/oracle` (a uv project).
  Regenerate with `cd tools/oracle && uv run gen_<area>.py`.
  Protocol frames, session crypto, config, advertisements, imaging, dithering and the full
  `prepare_image` pipeline match byte for byte.
- AES-CMAC and AES-CCM checked against RFC 4493 and RFC 3610 vectors.
- A fake 2.x firmware in the tests: auth, AES-CCM frames, direct write, and the pipe with
  SACKs, gap ACKs, reordering, lost frames and auto-complete.
- Terminal tests of `preview` with [tuitest](https://github.com/Gaurav-Gosain/tuitest): the real
  program on a pseudo-terminal with a fake display. Golden screens cover all nine colour schemes,
  window sizes from 64x14 to 200x60, and truecolor, 256, 16 and no colour. Worst-case file names,
  errors and windows, kitty image clean-up and clean exits are checked too.
- CI runs `go test -race -short` on Linux too. It skips the matcher test of all 2^24 colours,
  which the normal test job runs.
- Hardware e2e: `OPENDISPLAY_DEVICE=<mac> go test -tags hardware -run Hardware -v .`

## Tested hardware

This port is tested on **one** display. Other displays may work, but nobody has checked them.

| Item | Tested |
|---|---|
| Display | one OpenDisplay e-paper display: 800 x 480, black and white (MONO), passive buzzer, SHT40 sensor, battery |
| Firmware | OpenDisplay 2.27.1, encryption on |
| Host | Linux x86_64, BlueZ 5.85 |
| Run on it | CLI: `info`, `upload` (encrypted pipe), `buzz` (tones, melodies, chained frames), `volume` (read, and `-set` from 10% back to 50%), `reboot`, `sleep` (refused by its config), `shell` (also piped), `serve` (cancel, idle, planned and unplanned reconnect), `upload -state` (partial refresh), `preview` (text blocks; send full, then partial). Library hardware test: config read and write round trip, disconnect detection. |

Not tested on hardware:
- color and 4-gray panels, other sizes and other panel ICs;
- other boards and chips (for example nRF52 based displays);
- firmware 3.x;
- Windows and macOS at runtime (CI only builds and runs the unit tests; the macOS build needs cgo);
- partial refresh and the LED commands.

### Report another display

If you use a display that is not in the table, please
[open a device report](https://github.com/cr2007/go-opendisplay/issues/new?template=device-report.yml),
also when everything works. Include the output of `opendisplay info`. Remove the MAC address and
the device name first, and never post your encryption key.

## Go and Python compared

Measured on one computer against one 800x480 mono display at about 1 m, Go and Python alternating.
Every verdict comes from medians with IQRs. A tie means the IQRs overlap. Output bytes are identical in all cases.
Full tables, method and caveats: [docs/benchmarks.md](docs/benchmarks.md).

| Dimension | Go | Python 8.2.0 | Verdict |
|---|---|---|---|
| Start-up, `--help` | 1.6 ms, 6.5 MiB | 435 ms, 73 MiB | Go |
| CLI upload, wall time | 15.4 s | 16.0 s with `--no-wait`; 67.0 s by default | Tie (Go by default) |
| CLI upload, CPU time | 0.20 s | 1.58 s | Go |
| CLI upload, peak memory | 41 MiB | 97 MiB | Go |
| CLI info, wall time | 9.4 s | 8.6 s | Tie |
| CLI info, CPU and memory | 0.02 s, 9.7 MiB | 1.45 s, 75 MiB | Go |
| BLE transfer and panel refresh | 4.2 s and 4.2 s | 4.4 s and 4.2 s | Tie (set by the link and the panel) |
| Image prepare, 8 threads | faster in 6 of 12 cases | faster in 6 of 12 cases | Mixed |
| Image prepare, 1 thread | slower in all 12 cases | faster, 1.2x to 2.8x | Python |
| Install | one static binary, 4.7 MiB stripped | 97 MiB venv plus a Python 3.13 runtime | Go |
| Third-party dependencies (Linux) | 2 | 17 | Go |
| Platforms without a compiler | Linux amd64, arm64, armv7, 386, riscv64; Windows amd64, arm64 | no armv7 or Windows arm64 wheels | Go |
| macOS | needs a cgo build on a Mac (not tested) | works | Python |
| Feature scope | firmware 2.x subset (see the parity table) | full, including firmware 3.0, LAN and updates | Python |

The default Python CLI upload is slow for one reason. It allows 60 s for a redraw, and that allowance
also stretches a short 0.5 s wait during the pipe upload.

## Parity with py-opendisplay 8.2.0

| Area | State |
|------|-------|
| BLE scan, connect, advertisement parsing | Ported |
| Firmware 2.x encryption (0x0050 handshake, AES-CCM) | Ported |
| Config read, write, JSON import/export, clear | Ported |
| Image pipeline (fit, rotate, all dither modes, DBS, tone, gamut, palettes, encoders) | Ported |
| Upload: direct write, compressed, pipe with selective repeat | Ported |
| Reboot, deep sleep, power off, LED, buzzer, MSD, ident, raw | Ported (library), partly in CLI |
| Partial updates | `upload -state FILE`, `Device.Update` (pipe 0x80 only) |
| ICC profile conversion | Ported for RGB matrix profiles (package `icc`); lookup table and CMYK profiles are skipped with a warning |
| LAN transport (TCP, TLS-PSK) | Not yet |
| Firmware 3.0: SEC2 sessions, claim, key rotation, unclaim | Ported, checked against the reference vectors only (no 3.0 device) |
| Firmware 3.0: drive modes, migration, setup | Not yet |
| Firmware updates (SMP, Silabs OTA) | Not yet |
| NFC endpoint | Not yet |

## Roadmap

These features are planned and not yet built.

**Connection**
- [x] Detect a disconnect that the display starts. On Linux, tinygo bluetooth reports only disconnects that this program starts, so the BLE transport watches the BlueZ `Connected` property.
- [x] Reconnect after a dropped link: `shell` and `serve` connect again before the next command. Checked on the display with a reboot that the client did not ask for.
- [x] Research a shorter BLE connection interval. Result: a program without root cannot set it on Linux, and 2.x firmware asks for none. The lever is the firmware. See [docs/roadmap-research.md](docs/roadmap-research.md) section 1.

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
- [ ] LAN transport (TCP and TLS-PSK). Researched; waits for a display with LAN on. Go `crypto/tls` has no ECDHE-PSK. See [docs/roadmap-research.md](docs/roadmap-research.md) section 2.
- [ ] Firmware 3.0: SEC2 claim and sessions, drive modes, migration and setup. Researched; waits for a 3.0 device. See [docs/roadmap-research.md](docs/roadmap-research.md) section 5.
- [ ] Firmware updates (SMP and Silabs OTA). Researched; 2.x ESP32 has no OTA path. See [docs/roadmap-research.md](docs/roadmap-research.md) section 4.
- [ ] NFC endpoint. Researched; no 2.x firmware has it. See [docs/roadmap-research.md](docs/roadmap-research.md) section 3.
- [x] ICC profile conversion of source images: RGB matrix profiles. On 36961 test pixels and 4 profiles (Display P3, Adobe RGB, ProPhoto, Rec. 2020), the output equals LittleCMS 2.19 without optimization (0 pixels differ). Against Pillow 13.0.0 with default flags, at most 1 code value differs, in 1.5 to 2.4 percent of the pixels (max CIEDE2000 1.04).

**Build and test**
- [x] GitHub Actions: tests on Linux amd64 and arm64, Windows and macOS; cross builds for armv7, 386, riscv64 and Windows arm64.
- [x] TinyGo feasibility: which packages build, memory limits, and BLE central support per chip. See docs/research-tinygo.md.
- [x] Radio timing in the benchmarks from a btmon HCI trace. See [docs/benchmarks.md](docs/benchmarks.md), section "Radio timing (btmon)".
- [ ] Deep sleep timing on a display whose config allows sleep. Test plan in [docs/roadmap-research.md](docs/roadmap-research.md) section 6.

**Upstream**
- [ ] Client and firmware use the same nonce layout in both directions under one key. The fix is a direction bit in the firmware: Firmware draft pull request #84 (issue #169 is the 3.0 wish list). See [docs/roadmap-research.md](docs/roadmap-research.md) section 7.

## License

MIT. See `LICENSE` and `THIRD_PARTY_NOTICES.md`.

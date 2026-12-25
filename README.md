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

## CLI

```sh
opendisplay scan                                  # list the displays in range
opendisplay info                                  # device, display, power and hardware
opendisplay upload -fit cover photo.jpg           # send an image
opendisplay upload -dry-run -preview out.png photo.jpg
opendisplay buzz                                  # one short beep, to find a display
opendisplay buzz -melody "C6/8 E6/8 G6/8 R/16 C7/4"
opendisplay volume -set 10                        # quieter buzzer (50 is the loudest); restarts the display
opendisplay export-config config.json
opendisplay write-config config.json
opendisplay claim                                 # firmware 3.x: claim, type the code, save the key
opendisplay rotate-key                            # firmware 3.x: a new key from the display
opendisplay reboot
opendisplay sleep -s 600
opendisplay raw -cmd 0043
opendisplay shell                                 # connect once, then type commands
opendisplay serve                                 # hold the link; later calls use it
opendisplay preview photo.jpg                     # tune the dither in a terminal UI, then send
opendisplay render-demo board.png                 # a 1-bit status board, no browser
opendisplay upload -exact board.png               # send its pixels unchanged
```

Run `opendisplay help COMMAND` to see the flags and examples of a command.

The display is `-d ADDRESS` (or an advertised name), else `$OPENDISPLAY_DEVICE`, else the only
display that answers the scan. The scan takes 5 s; when no display answers in that time, it waits up to
20 s for the first one. When several displays answer, the CLI lists them and asks for `-d`.

Results go to stdout and status goes to stderr. On a terminal, one status line shows the stage
and the upload progress. Exit status: 0 ok, 1 error, 2 usage error, 130 interrupted (Ctrl-C).
Ctrl-C during an upload closes the link. The first Ctrl-C prints `stopping (press Ctrl-C again to quit at once)` at once, then
the CLI stops the melody and closes the link, which can take up to 5 s. A second Ctrl-C quits at once.
SIGTERM (`kill`, `timeout`, `systemctl stop`) stops the command in the same way, ends a
shell or `serve`, and prints `stopping (send SIGTERM again to quit at once)`. A second
SIGTERM or Ctrl-C quits at once. After the link is closed, `serve` exits 0, so its systemd
unit needs no extra setting. Each other command and the shell end by SIGTERM: a shell shows
status 143, and systemd marks an unfinished `Type=oneshot` unit as failed. On Windows, and
as PID 1 in a container, they exit with status 143 instead.
Ctrl-C while `claim` waits for the button hold sends ABORT and ends the command.

### Partial refresh

`upload -state FILE` keeps the shown frame in FILE. The next upload with the same FILE sends only
the change, as a partial refresh with no full flash, when the display allows it: a 1-bit panel,
pipe write, and `partial_update` in the config. Else it sends a full frame. FILE uses the
py-opendisplay state format. On the tested display, a full frame takes 6.3 s and a partial
refresh 3.7 s through `serve`. The same frame again sends nothing (0.2 s).
After a reboot (the advert reboot flag), the same frame goes again in full, because the panel shows
the boot screen. The flag can stay set for up to 60 s after the next connect, so a quick second
upload can also go full. FILE is empty while a frame goes out, so a stopped upload leaves no state.
An upload by another program, without FILE, makes FILE stale: delete FILE after it, or use `-verify`.
With `-verify`, the display checks what it shows when the image did not change, and gets the full
frame when it shows something else. The check is a partial refresh: on the tested display, which
refreshes only the whole panel, an unchanged upload takes 17 to 20 s in place of 11 s.
After 5 partial refreshes in a row, the next upload sends a full frame (`-full-after N`; 0 never
does). In a webcam test, partial refreshes faded the black by 6 to 12 percent, and the ghost that a
later full refresh showed grew with the chain: about 1 percent after 2 partials, 3 percent after 10.

Only uploads with FILE may change the panel. After an upload without it, delete FILE: when the new
frame equals the frame in a stale FILE, nothing is sent, because the display cannot report what it
shows. A display that shows another frame refuses a partial, and the upload then sends a full frame.

`scan -json` and `info -json` print JSON. `info -json` never holds the key or the Wi-Fi password.
`upload` reads stdin for the IMAGE `-`. `write-config` asks before it writes; when stdin is not
a terminal, pass `-y`.

`upload` converts an embedded ICC profile (PNG iCCP, JPEG APP2) to sRGB before it dithers, as
py-opendisplay does. A Display P3, Adobe RGB or ProPhoto photo keeps its colors. The converter
reads RGB matrix and curve profiles. For another kind (lookup table, CMYK), it keeps the pixels
and prints one warning line. It skips a profile whose description names sRGB. The output equals
LittleCMS 2.19 without optimization, and it is within 1 code value of Pillow 13.0.0 with default
flags. See `icc/testdata/README.md`.

### Status screens

The `screen` package paints 800x480 1-bit status screens by the rules of the
[TRMNL framework](https://github.com/usetrmnl/trmnl-framework) 3.4.7, with no browser: the
16x16 grey tiles, border levels, dotted frames, the TRMNL pixel fonts, Inter and Inter Bold, the title bar,
value, label, description, item, progress bar, divider, the full view and the 2x2 mashup, and
dark mode. A `Style` can have a chain of fallback fonts for the glyphs that its font does not
have (`screen.NewFont` loads TTF and OTF, `screen.NewFonts` TTC and OTC; see
[ADR 16](docs/adr/0016-font-fallback.md)). `render-demo` writes its demo board. `upload -exact` sends a PNG of pure black and
white at the panel size with no fit, resize or dither; `-state` works with it.

The demo rebuilds the framework baseline `composition-1bit.png`.
Against that Chromium screenshot thresholded at 50 percent, 0 pixel-font text pixels, 6 tile
pixels and 9 border pixels differ (`go test ./screen -run Reference -v`). The rest are in the
corners of fractional or antialiased boxes. Inter text differs (1163 px): this package draws
the default instance of the variable font, without Chromium's optical size and antialiasing.

### Shell

`opendisplay shell` connects once, reads the config once and shows a prompt with the display
name, for example `OD123456> `. Type `upload`, `buzz`, `info`, `reboot`, `sleep`, `raw` or
`export-config` with the same flags as on the command line. They run on the same link.
Quotes keep spaces in an argument: `buzz -melody 'C6/8 E6/8'`. Type `help`, `help COMMAND`,
`exit` or `quit`, or press Ctrl-D to exit.

Ctrl-C stops the command that runs and returns to the prompt. At the prompt, Ctrl-C clears
the line. When the link drops, the shell prints `Link lost. Reconnecting.` and connects again
before the next command. After `reboot` or `sleep` it connects again only when a command needs
the display.

With no terminal on stdin, the shell reads one command per line, shows no prompt and stops at
the first error:

```sh
printf 'buzz\ninfo\nupload photo.png\n' | opendisplay shell
```

### Preview

`opendisplay preview IMAGE` connects, then shows the image as the panel will show it. The right
column holds the settings in four groups: ink (dither mode, palette), place (fit, rotation), light
(exposure, saturation, tone, gamut) and display (the buzzer volume). Arrows choose and change, and
the underlined letter of a name goes to it: `r` `r` turns the image by 90 degrees. A line at the
bottom explains the selected value. A dot marks a setting that differs from its default, and a notch
shows the default on its bar. `x` resets the setting, `X` resets all. The image follows about 0.1 s
after the last change. `c` shows four dither modes side by side, and `1` to `4` picks
one. `z` shows the panel pixels 1:1, one pixel in each half cell; shift with an arrow, or `H J K L`,
pans. `s` sends the frame. The first send is a full refresh. Later sends change only the pixels that
differ, as a partial refresh with no flash, when the display allows it. `b` beeps. A new volume
waits for enter, because it restarts the display.

Images use kitty graphics (Unicode placeholders) in Ghostty, kitty and WezTerm when the terminal
has 256 colours or more, and coloured text blocks elsewhere; `-image blocks` forces the blocks. A text block shows only
the inks of the panel, never a blend: the frame is scaled to the cells and dithered again with the
same mode, so the tones stay.
With `NO_COLOR` set, the image shows as shade glyphs. `-no-motion` turns the bar animations off;
a slow dither still shows a busy text.

### Serve

`opendisplay serve` connects once and holds the link. Then it waits on a Unix socket:
`$XDG_RUNTIME_DIR/opendisplay.sock`, else `/run/user/UID/opendisplay.sock`, else `opendisplay.sock` in the
folder `opendisplay-UID` of the temp folder. So a cron job finds the same serve. The socket has mode 0600. serve and its callers refuse a folder that is a link, belongs to another
user or is open to other users.
While it runs, `info`, `upload`, `buzz`, `volume`, `export-config`, `reboot`, `sleep` and `raw`
in other terminals or scripts use its link. They skip the connect. `serve` holds the device lock, so a
command for another display (`-d` or `$OPENDISPLAY_DEVICE`) fails until `serve` stops. Windows has no
device lock: there the command connects on its own.

```sh
opendisplay serve &
opendisplay buzz                  # 0.1 s, not 7 to 13 s
opendisplay upload photo.png
```

Commands run one at a time, in the folder of the caller. Output, the status line and the exit
code come back to the caller. Ctrl-C in the caller stops its command. Ctrl-C in serve stops
serve. A lost link connects again before the next command, as in the shell. `shell` and
`write-config`, `claim`, `rotate-key` and `unclaim` refuse to start while serve runs, because a second session breaks the session of
serve.

### Shell completion

`opendisplay completion bash|zsh|fish` prints a completion script. It completes the commands,
the flags, the flag values, image and JSON files, and the addresses of the key files. Install it
for one user:

```sh
# bash (needs bash-completion)
dir=${XDG_DATA_HOME:-$HOME/.local/share}/bash-completion/completions
mkdir -p "$dir" && opendisplay completion bash > "$dir/opendisplay.bash"
# zsh: write it to a directory in $fpath, then run compinit
mkdir -p ~/.zfunc && opendisplay completion zsh > ~/.zfunc/_opendisplay
# fish
opendisplay completion fish > ~/.config/fish/completions/opendisplay.fish
```

For zsh, put `fpath=(~/.zfunc $fpath)` in `~/.zshrc` before `autoload -Uz compinit && compinit`.

### Encryption key (firmware 2.x)

Put the 16-byte key as 32 hex characters in
`~/.config/go-opendisplay/keys/<MAC without colons>.key`, mode 0600, or pass `-key-file`.
The CLI never prints the key. An exported config holds the key, so `export-config`
writes it with mode 0600.
On macOS, CoreBluetooth hides the MAC: `scan` shows a UUID instead, and the key file name is
that UUID in capitals, with its dashes (`keys/<UUID>.key`). The hint of a missing key shows the
exact name. `-d` takes the UUID or the display name.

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

# TinyGo feasibility for go-opendisplay

Date: 2026-11-23. Scope: can the repo run on ESP32-S3, ESP32-C3 or nRF52840 under TinyGo, as a hub or
as a protocol-only client. Read only for the repo. No hardware was used. No Go code in the repo was changed.
No dependency was installed. TinyGo 0.44.0 was already installed locally and was used for builds only.

Status key: **verified** (read in source, docs or a command output), **unverified** (secondary source or
estimate), **contradicted** (two sources disagree; both cited), **not found** (search found nothing; places
searched are listed), **likely** or **unlikely** or **unknown** (for package verdicts; reason given).

Access date for all web sources: 2026-11-23.

Repo paths are relative to the go-opendisplay root. `TG:` means the local TinyGo 0.44.0 install
(`targets/`, `src/`). `BT:` means the local `tinygo.org/x/bluetooth` v0.17.0 source
(`go list -m -f '{{.Dir}}' tinygo.org/x/bluetooth`).

## 1. TinyGo release and targets

| Finding | Status | Source |
|---|---|---|
| Latest release is v0.44.0, published 2026-10-28 | verified | `gh api repos/tinygo-org/tinygo/releases/latest` (2026-11-23). URL: https://github.com/tinygo-org/tinygo/releases/tag/v0.44.0 |
| v0.44.0 builds against LLVM 23 and drops LLVM below 15 | verified | Release page (WebFetch, 2026-11-23) |
| v0.44.0 adds cores scheduler support for ESP32-S3, with core affinity | verified | Release page (WebFetch, 2026-11-23) |
| v0.44.0 adds USB-OTG device support and flash BlockDevice for ESP32-S3 | verified | Release page (WebFetch, 2026-11-23) |
| v0.44.0 says ESP32-S3 and ESP32-C3 can boot images with large flash segments | verified | Release page (WebFetch, 2026-11-23) |
| v0.44.0 release notes do not mention nRF52840 or Bluetooth | verified (absence in the page text) | Release page (WebFetch, 2026-11-23) |
| Local install is TinyGo 0.44.0 with Go 1.27.4 and LLVM 22.1.4 | verified | `tinygo version` (command output) |
| ESP32-C3 target exists (chip target, not buildable directly) | verified | `TG: targets/esp32c3.json:10` (lists `espradio`). Building the chip target fails: "target is inheritable-only". Use a board target. |
| ESP32-S3 chip target and board targets exist | verified | `TG: targets/esp32s3.json` (build tags include `espradio`, line 6). Board targets exist (`*-esp32s3.json`). |
| nRF52840 board targets exist | verified | `TG: targets/nrf52840.json`, `targets/nrf52840-mdk*.json`, `targets/feather-nrf52840*.json` (names only) |
| Supported boards list on the TinyGo site | verified | https://tinygo.org/docs/reference/microcontrollers/ (WebFetch, 2026-11-23). ESP32-C3: one featured board and one supported board. ESP32-S3: one featured board. nRF52840: several supported boards. |
| The site's Supported Boards list has no ESP32-S3 entry | **contradicted** by `TG: targets/esp32s3.json` and the featured ESP32-S3 board on the same page | WebFetch page vs local targets |

## 2. Language and standard library support

| Item | Status | Source |
|---|---|---|
| `reflect` was re-implemented. "Most of it works." Some parts are not fully supported. | verified | https://tinygo.org/docs/reference/lang-support/ (WebFetch, 2026-11-23) |
| Standard library: "many packages do not yet compile." Importable does not mean full use. | verified | same page |
| encoding/json: importable yes, passes tests no (linux/amd64) | verified | https://tinygo.org/docs/reference/lang-support/stdlib/ (WebFetch, 2026-11-23) |
| math, image, compress/zlib, errors, sync, container/heap, unicode: importable yes, passes tests yes | verified | same page |
| fmt, strconv, image/color, image/draw, bytes, time, reflect: importable yes, passes tests no | verified | same page |
| Goroutines and channels | **unverified**. The lang-support page fetched has no goroutine table. The v0.44.0 notes mention core affinity for the cores scheduler. No goroutine statement was quoted. | TG: `src/` not read for scheduler |
| crypto/aes, crypto/cipher, crypto/rand, hash/adler32 | build test passes (section 4). Runtime not checked. | build test |

## 3. Bluetooth (`tinygo.org/x/bluetooth` v0.17.0)

### 3.1 Support matrix

Source: `BT: README.md:111-125`, the "Current support" table (verified, read 2026-11-23).

| Feature | Nordic (SoftDevice) | ESP32 (NINA-FW) | CYW43439 | ESP32-C3 and ESP32-S3 (espradio) |
|---|---|---|---|---|
| Scanning | yes | yes | yes | yes |
| Connect to peripheral (central) | yes | yes | yes | yes |
| Write peripheral characteristics | yes | yes | yes | yes |
| Receive notifications | yes | yes | yes | yes |
| Advertisement, local services | yes | yes | yes | yes |

The table gives the central role (scan, connect, write, notify) for every listed chip path. The central role
is what the repo needs for a hub.

### 3.2 How ESP32 BLE works in this library

- The espradio path uses the `espradio` build tag (`BT: adapter_espradio.go:1`, `BT: adapter_hci.go:1`,
  `BT: gap_hci.go:1`, `BT: gattc_hci.go:1`). Verified.
- `BT: README.md:366-370`: the ESP32, ESP32-C3 and ESP32-S3 support uses the `espradio` package. It talks to the
  radio through the Virtual HCI (VHCI) interface. TinyGo 0.42 or later is required. TinyGo sets the
  `espradio` tag for ESP32 targets. **verified**.
- `espradio` is a separate module (`tinygo.org/x/espradio`). A build of the bluetooth package needs its go.sum
  entry. Observed error: "missing go.sum entry for module providing package tinygo.org/x/espradio". **verified**
  (build output, 2026-11-23).
- **Contradicted**: `BT: README.md:370` and the section title name ESP32-C3 and ESP32-S3 only. `BT: CHANGELOG.md:55-56`
  says "espradio: add the classic ESP32 (#483)" in the release notes for v0.17.0. `TG: targets/esp32.json:6`
  has the `espradio` build tag. Classic ESP32 BLE through espradio is **unverified** on hardware.

### 3.3 Nordic path

- Central and advertising files need a SoftDevice build tag. `BT: gap_nrf528xx-central.go:1` needs one of
  `softdevice && s132v6`, `s140v6` or `s140v7`. `BT: gattc_sd.go:1` has the same tags. `BT: adapter_nrf528xx-peripheral.go:1`
  needs `softdevice && s113v7`. **verified**.
- A bare nRF52840 build with no SoftDevice tag has no central adapter in this library. **verified** from the tags.
  Not found: a non-SoftDevice nRF central adapter in `BT/` (listed `adapter_*.go` and the build tags).
- The nRF52840 central path therefore needs the Nordic SoftDevice (S140). **verified** (tags). Its RAM use and
  licence terms were not checked.

### 3.4 Repo BLE transport

- `transport/ble/watch_linux.go` imports `github.com/godbus/dbus/v5`. `transport/ble/watch_other.go:1` is
  `//go:build !linux`. **verified** (file read).
- Build of the transport package fails on the ESP32-S3 board target, the ESP32-C3 board target and the nRF52840
  board target with `godbus` errors (`undefined: syscall.UnixCredentials`). **verified** (build output).
- Cause (inferred, **unverified** against the TinyGo source): TinyGo builds with the `linux` file suffix for these
  targets, so the `_linux.go` file is selected. Fix: build tags on the transport package, or a `!tinygo` tag on the
  Linux file. No change was made.

## 4. Package build results

Each row was built with `tinygo build -target=<target> -o <file>` in a scratch module outside the repo
(`replace` to the repo path). Exit code 0 means the package type-checked and linked. No code was run on a board.

| Package | ESP32-S3 board target | ESP32-C3 board target | nRF52840 board target | Verdict | Reason |
|---|---|---|---|---|---|
| `payload` (buzzer, LED, ident) | built (191 584 B) | built (189 632 B) | built (172 080 B) | likely | Used `regexp` until 2027-01-01, and `strconv`, `strings`. All compiled. |
| `protocol` | built (7 080 B) | built (4 872 B) | built (8 836 B) | likely | `encoding/binary`, `errors`, `fmt`. |
| `advert` | built (7 064 B) | built (4 840 B) | built (8 852 B) | likely | `bytes`, `encoding/binary`, `math`. |
| `config` | built (7 064 B) | built (4 840 B) | built (8 852 B) | likely with a caveat | Uses `encoding/json`. Builds. Runtime JSON is not tested. TinyGo lists encoding/json as failing its tests on linux/amd64 (section 2). |
| `dither` | built (9 968 B) | built (7 856 B) | built (11 136 B) | likely | `image`, `image/color`, `math`, `math/bits`, `sync/atomic`. Builds. Runtime and speed not tested. |
| `imaging` | built (7 064 B) | built (4 840 B) | built (8 852 B) | likely | `crypto/rand`, `hash/adler32`, `image/draw`. Builds. `image/draw` does not pass TinyGo tests (section 2). |
| `palettes` | built (9 936 B) | built (7 840 B) | built (11 152 B) | likely | `embed` and `dither`. Builds. |
| `internal/aesmode` (copy) | built | not built | not built | likely | Uses `crypto/aes`, `crypto/cipher`, `crypto/subtle`. Built as a copy in the scratch module (import path changed). Only the S3 target was run. |
| `internal/par` (copy) | built | not built | not built | likely | `runtime` and `sync`. Built as a copy. Goroutine use not tested at run time. |
| repo root package (`Device`, session, upload, `Prepare`) | built (219 928 B) | not built | not built | likely | Type-checks and links on the S3 target. The build passes, so it pulls in no `godbus` code. C3 and nRF not built. |
| `transport/ble` (repo) | **fails** | **fails** | **fails** | unlikely as is | `godbus` via `watch_linux.go` (section 3.4). Fixable with build tags. |
| `tinygo.org/x/bluetooth` (adapter enable only) | built (207 240 B) | not built | not built | likely (central) | `espradio` path. Enable call only. No scan on hardware. |
| `cmd/opendisplay` (CLI) | not built | not built | not built | unlikely | CLI with `flag`, `os/signal`, `text/tabwriter`, image codecs. Not an MCU workload. Not built (not tested). |
| `tools/bench/odbench` | not built | not built | not built | unknown | Not read. |

Build output sizes are linked sizes with dead code removed. They are not runtime RAM use.

The copies of `internal/aesmode` and `internal/par` are not the exact repo files. They are byte copies of the
package sources in the scratch module. Their build result is for the copy.

## 5. Memory

### 5.1 Target chips

| Chip | On-chip RAM | Source | Linker DRAM segment | Source |
|---|---|---|---|---|
| ESP32-S3 | 512 KB internal SRAM (524 288 B) | https://www.espressif.com/en/products/socs/esp32-s3 (WebFetch, 2026-11-23). PSRAM is supported by the chip. | 416 KB (425 984 B). SRAM1 only, SRAM0 is used by the instruction cache. | `TG: targets/esp32s3.ld:18-19` |
| ESP32-C3 | 400 KB internal RAM (409 600 B) | https://www.espressif.com/en/products/socs/esp32-c3 (WebFetch, 2026-11-23) | 0x4E710 = 321 296 B. It ends at the WiFi and ROM boundary. | `TG: targets/esp32c3.ld:31-32` |
| nRF52840 | 256 KB RAM (262 144 B), 1 MB flash | https://www.nordicsemi.com/Products/nRF52840 (WebFetch, 2026-11-23). Bluetooth 5.4 in the comparison table. | 256 KB | `TG: targets/nrf52840.ld:5` |

PSRAM on the S3 is a chip feature (verified). Whether a board has PSRAM, and whether TinyGo uses it as heap on
these targets, was **not checked**.

### 5.2 800x480 mono frame and the image pipeline

Sizes are computed from the repo code. W times H is 384 000 pixels.

| Buffer | Size (bytes) | Code |
|---|---|---|
| Packed 1 bpp frame, sent to the device | 48 000 | `imaging/encode.go:43-61` (`packBits`, `Encode1bpp`). 800/8 = 100 bytes per row, 480 rows. |
| `imaging.Normalize` RGBA copy | 1 536 000 | `imaging/source.go:44-47` (`image.NewRGBA`, 4 bytes per pixel) |
| `dither.toRGB` flat RGB | 1 152 000 | `dither/dither.go:126-135` (3 bytes per pixel) |
| Preprocess `lin` buffer (`[][3]float64`) | 9 216 000 | `dither/dither.go:211-216` (24 bytes per pixel). Runs on the default options (`Anchor: true`, `dither/dither.go:81-83`). |
| Preprocess `out` bytes | 1 152 000 | `dither/dither.go:216` (3 bytes per pixel) |
| Snap mask (`[]uint16`) | 768 000 | `dither/dither.go:161-175`. Default `Snap: true`. |
| Error-diffusion work buffer (`[]float64`, 3 per pixel) | 9 216 000 | `dither/dither.go:367-373`, used by `errorDiffusion` (`dither/dither.go:375-379`). Default mode Burkes. |
| Error-diffusion index output (`[]uint8`) | 384 000 | `dither/dither.go:379` |
| `image.Paletted` result | 384 000 | `dither/dither.go:110-111` (`image.NewPaletted`, one byte per pixel) |
| DBS refinement (optional, off by default) | 24 576 000 | `dither/dbs.go:237-260` (`target` and `cpe` at 24 bytes per pixel, `e` at 8, `correlate` output at 8). Only when `Options.DBS` is set. |

Totals for one `Prepare` call (`prepare.go:49-80`):

- Sum of the default allocations, without DBS: 23 856 000 bytes (about 22.75 MiB). This is an upper bound from
  summing allocation sizes. Peak live memory was **not measured**. Go may free some buffers before the end.
- With DBS: about 48.4 MB (sum, unmeasured).
- The frame that goes to the device: 48 000 bytes (9.2 percent of the S3 DRAM segment, 14.9 percent of the C3
  segment, 18.3 percent of the nRF52840 RAM).

Device-side frame storage was not sized. The firmware uses a FastEPD framebuffer (`Firmware/src/config_parser.cpp:118`
comment). **unverified** for this panel.

Protocol transfer size (derived, not run): with the pipe frame overhead of 3 bytes (`protocol/protocol.go:81`) and a
244-byte frame limit (`protocol/protocol.go:80`), 48 000 bytes need 200 writes of 241 bytes. Encryption changes this.
Derived, not run.

## 6. Verdicts

| Use case | Verdict | Why |
|---|---|---|
| A. ESP32-S3 or nRF52 hub that does the full image pipeline (`Prepare`, dithering, encoding) on the chip | **Not feasible** (with the current code). | The default pipeline allocates about 23.9 MB in sum. The S3 DRAM segment is 416 KB, and its total SRAM is 512 KB. Even with PSRAM (S3, board-dependent), the heap use is unmeasured and TinyGo PSRAM support was not checked. |
| B. ESP32-S3 hub that receives pre-dithered frames and pushes them to displays over BLE (central role) | **Likely feasible**, to be tested on hardware. | The central role is listed for espradio (section 3.1). The 48 KB frame fits in the 416 KB DRAM segment with room for the BLE stack. BLE stack RAM use was not measured. The repo transport package does not build as-is (section 3.4), so it needs build-tag work first. |
| C. ESP32-C3 hub, same as B | **Unknown to likely.** | Central role is listed for espradio. The C3 DRAM segment is 321 KB, which leaves less room than the S3. A 48 KB frame still fits. The C3 is not a PSRAM part. Test on hardware. |
| D. nRF52840 hub, same as B | **Unlikely** without a SoftDevice. | The central role needs a SoftDevice build tag (section 3.3). Using the SoftDevice adds its own licence and RAM use, not measured here. |
| E. Protocol layer only (`payload`, `protocol`, `advert`, `config`), with images prepared on a PC | **Likely feasible** on ESP32-S3, ESP32-C3 and nRF52840 targets. | All four packages build (section 4). Caveats: `encoding/json` does not pass TinyGo's own tests, so the config parser needs a run test. `internal/aesmode` (encryption) builds as a copy but is not run. |

Verdicts are from build tests and source reading. None was run on a board.

## 7. Claims not verified

- Goroutine and channel behaviour under TinyGo for `internal/par` and the transport code. Not run.
- Whether TinyGo uses the ESP32-S3 PSRAM as heap on any board target. Not checked.
- The TinyGo cause of the `godbus` build failure (GOOS tag on `_linux.go` files). Inferred from the build output.
- The classic ESP32 espradio support (section 3.2 contradiction). Not run.
- BLE stack RAM use on ESP32-S3, ESP32-C3 and nRF52840. Not measured.
- The FastEPD framebuffer size for this panel. Not read in full.
- The runtime behaviour of `encoding/json` in `config` under TinyGo.
- The repo root package at run time (it only links).
- `tools/bench/odbench`. Not read or built.
- The scratch-module copies of `internal/aesmode` and `internal/par` are not the exact repo files.
- The Espressif and Nordic RAM figures come from their product pages (WebFetch summaries), not from the datasheets.

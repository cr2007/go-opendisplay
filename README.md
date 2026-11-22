# go-opendisplay

A Go port of [py-opendisplay](https://github.com/OpenDisplay/py-opendisplay): a library and a
single static CLI for OpenDisplay e-paper displays over Bluetooth LE.

## Install

```sh
go install github.com/cr2007/go-opendisplay/cmd/opendisplay@latest
```

The binary has no runtime dependencies. On Linux it uses BlueZ over D-Bus.

## CLI

```sh
opendisplay scan
opendisplay info    -d AA:BB:CC:DD:EE:FF
opendisplay upload  -d AA:BB:CC:DD:EE:FF -fit cover -dither floyd_steinberg photo.jpg
opendisplay export-config -d AA:BB:CC:DD:EE:FF config.json
opendisplay write-config  -d AA:BB:CC:DD:EE:FF config.json
opendisplay reboot  -d AA:BB:CC:DD:EE:FF
opendisplay sleep   -d AA:BB:CC:DD:EE:FF -s 600
opendisplay raw     -d AA:BB:CC:DD:EE:FF -cmd 0043
```

`-d` takes a MAC address or an advertised name.

### Encryption key (firmware 2.x)

Put the 16-byte key as 32 hex characters in
`~/.config/go-opendisplay/keys/<MAC without colons>.key`, mode 0600, or pass `-key-file`.
The CLI never prints the key. An exported config holds the key, so `export-config`
writes it with mode 0600.

## Library

```go
conn, _ := ble.Dial(ctx, "AA:BB:CC:DD:EE:FF")
dev, _ := opendisplay.Open(conn, key) // key is nil for an open device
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
```

| Package | Contents |
|---------|----------|
| `opendisplay` | `Device`: auth, config read/write, upload (direct write and pipe), reboot, sleep, LED, buzzer, `Prepare` |
| `protocol` | Wire constants, frame builders, response parsers |
| `transport/ble` | Scan, find and connect |
| `config` | TLV config parse, serialize, JSON import/export |
| `imaging` | Normalize, rotate, Pillow-exact fit, encoders, 9-bit-window zlib, partial-update helpers |
| `dither` | Port of epaper-dithering 7.0.1 |
| `palettes` | Measured and ideal palettes per panel |
| `advert` | Advertisement (MSD) parsing |
| `payload` | LED, buzzer, firmware version and ident payloads |

## How correctness is checked

- Golden tests against the Python reference, pinned in `tools/oracle` (a uv project).
  Regenerate with `cd tools/oracle && uv run gen_<area>.py`.
  Protocol frames, session crypto, config, advertisements, imaging, dithering and the full
  `prepare_image` pipeline match byte for byte.
- AES-CMAC and AES-CCM checked against RFC 4493 and RFC 3610 vectors.
- A fake 2.x firmware in the tests: auth, AES-CCM frames, direct write, and the pipe with
  SACKs, gap ACKs, reordering, lost frames and auto-complete.
- Hardware e2e: `OPENDISPLAY_DEVICE=<mac> go test -tags hardware -run Hardware -v .`

## Parity with py-opendisplay 8.2.0

| Area | State |
|------|-------|
| BLE scan, connect, advertisement parsing | Ported |
| Firmware 2.x encryption (0x0050 handshake, AES-CCM) | Ported |
| Config read, write, JSON import/export, clear | Ported |
| Image pipeline (fit, rotate, all dither modes, DBS, tone, gamut, palettes, encoders) | Ported |
| Upload: direct write, compressed, pipe with selective repeat | Ported |
| Reboot, deep sleep, power off, LED, buzzer, MSD, ident, raw | Ported (library), partly in CLI |
| Partial updates | Helpers ported in `imaging`; upload flow not yet |
| ICC profile conversion | Deferred |
| LAN transport (TCP, TLS-PSK) | Not yet |
| Firmware 3.0: SEC2 claim and sessions, drive modes, migration, setup | Not yet |
| Firmware updates (SMP, Silabs OTA) | Not yet |
| NFC endpoint | Not yet |

## License

MIT. See `LICENSE` and `THIRD_PARTY_NOTICES.md`.

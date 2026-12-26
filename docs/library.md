# Library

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
([ADR 11](adr/0011-device-commands.md) items 10 to 12).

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
| `dither` | Port of epaper-dithering, compared with version 7.1.0 |
| `palettes` | Measured and ideal palettes per panel |
| `advert` | Advertisement (MSD) parsing, button bytes, `PressTracker`, `BatteryFilter` |
| `payload` | LED, buzzer, firmware version and ident payloads |
| `opendisplaytest` | A fake display for app tests: runs the real `Device.Update` and records the refresh kind, partial rectangle, frames and wire bytes of each upload, with faults per upload. `SetKey` gives it SEC2 encryption (no claim). It refuses what the firmware refuses (wrong size, bad partial rectangle, seq out of the window) when its config has a display |
| `screen` | 1-bit status screens by the TRMNL framework rules ([screen.md](screen.md)) |
| `devicelock` | The lock file that keeps two programs on one computer off one display |

To turn a MIDI file or a one-voice audio file (WAV, MP3, FLAC, Ogg Vorbis) into a buzzer melody,
use [piezotone](https://github.com/cr2007/piezotone). It is a separate, cgo-free library, so this SDK
gets no audio dependency:

```sh
go install github.com/cr2007/piezotone/cmd/piezotone@latest
opendisplay buzz -melody "$(piezotone song.mid)"
```

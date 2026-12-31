# Library

A Go program can send images, change the settings and use the buzzer, as the command line does. The [README](../README.md#quick-start-library) has a complete
program that sends an image. This page shows the next steps.

- [Send only the change](#send-only-the-change)
- [Read the buttons](#read-the-buttons)
- [Set the buzzer volume](#set-the-buzzer-volume)
- [Play a song](#play-a-song)
- [Tell a refusal from a lost link](#tell-a-refusal-from-a-lost-link)
- [Test your program without a display](#test-your-program-without-a-display)
- [Packages](#packages)

## Open the display

```go
dev, found, err := ble.Open(ctx, "", "")
```

- **The first text** is the address or the name of the display. When both texts are empty, `Open` takes the display
  of your only key file. Else an empty first text means the only display in range.
- **The second text** is the path of a key file. When it is empty, `Open` uses the
  [default key file](cli.md#encryption-key-firmware-2x). When you have key files, the display must then have one too. Or
  give its address. This stops a false display that uses a known name.
- **A lost connection.** After `ErrDisconnected` or `ErrSessionLost`, close the device and call `ble.Open` again.
- **A quiet connection.** The display closes a connection that gets no command for 2 minutes. To keep it open, call
  `dev.ReadMSD()` each minute, from the goroutine that uses `dev`. A display with deep sleep does not sleep while the
  connection is open.

## Send only the change

`Update` compares the new picture with the last one and sends only the change, with no flash.
[Partial refresh](partial-refresh.md) explains when a display can do this.

```go
var state imaging.PartialState // keep it between updates

data, dots, err := opendisplay.Prepare(img, opendisplay.TargetFor(caps), options)
if err != nil {
	return err
}
frame := opendisplay.Frame{Data: data, Compressed: imaging.Compress(data)}
o := opendisplay.UploadOptionsFor(cfg.Displays[0])
o.FullAfter = 5               // clean the panel after 5 partial refreshes
o.Rebooted = found.Rebooted() // after a restart, send an unchanged picture too
result, err := dev.Update(dots, frame, &state, o)
```

`cfg`, `caps` and `img` are the same as in the README program, and `options` is its `PrepareOptions`. Set `Rebooted` only
for the first update after `ble.Open`.

To keep the state after your program ends, save the bytes of `state.MarshalBinary` in a file, and load them with
`UnmarshalBinary`. After an upload that did not use the state, call `state.Invalidate`.

## Read the buttons

A display reports its buttons in two ways:

- **No connection:** in the Bluetooth message that it sends all the time. Read it with `ble.Find`.
- **Connected:** the display sends no such message. Ask for the same data with `ReadMSD`.

Give both to one `PressTracker`. It reports each press once, also a very short one:

```go
tracker := advert.PressTrackerFor(cfg.BinaryInputs)
for {
	msd, err := dev.ReadMSD()
	if err != nil {
		return err
	}
	report, err := advert.Parse(msd)
	if err != nil {
		return err
	}
	for _, press := range tracker.Feed(report) {
		fmt.Println("button", press.ButtonID, "count", press.Count)
	}
	time.Sleep(200 * time.Millisecond)
}
```

The tracker needs two equal reports before it counts, so a press before that is lost. Buttons that share one input pin
also share one count. [ADR 11](adr/0011-device-commands.md), items 10 to 12, has the details.

## Set the buzzer volume

```go
err := dev.SetBuzzerVolume(cfg, 20) // 1 to 50, and 50 is the loudest
```

The next tone has the new volume. The connection stays open.

## Play a song

[piezotone](https://github.com/cr2007/piezotone) turns a MIDI file, or a recording of one voice (WAV, MP3, FLAC, Ogg
Vorbis), into a melody for the buzzer. It is a separate program, so this library needs no audio code:

```sh
go install github.com/cr2007/piezotone/cmd/piezotone@latest
opendisplay buzz -melody "$(piezotone song.mid)"
```

## Tell a refusal from a lost link

The display can refuse a command, for example a melody for a buzzer that it does not have. The link is then still good,
so do not connect again:

```go
switch err := dev.Buzzer(0, melody); {
case errors.Is(err, opendisplay.ErrRefused):
	fmt.Println("the display said no:", err)
case errors.Is(err, opendisplay.ErrDisconnected):
	// open a new link
}
```

`ErrRefused` also matches the special refusals, such as `ErrPanelBusy` and `ErrNoConfig`.

## Test your program without a display

`opendisplaytest` is a display in software. Your test runs the real `Device` on it, and then reads what the display got:

```go
display, err := opendisplaytest.New(cfg)
if err != nil {
	t.Fatal(err)
}
dev, err := opendisplay.Open(display.Connect(), nil)
if err != nil {
	t.Fatal(err)
}
// Run your code with dev, then look at the uploads.
first := display.Uploads()[0]
fmt.Println(first.Partial, first.Rect, first.WireBytes)
```

- It refuses what a real display refuses, for example a picture of the wrong size.
- `Fail` makes an upload go wrong, so you can test your error code.
- `SetKey` turns on the encryption of firmware 3.x, and `ClaimMode` makes a display that waits for a claim.

## Packages

Start with these:

| Package | What it does |
|---|---|
| `opendisplay` | The display: send, update, settings, buzzer, LED, restart, sleep. `Prepare` makes a frame from an image |
| `transport/ble` | Find and connect a display over Bluetooth |
| `config` | The settings of a display, and their JSON file |
| `imaging` | Fit, rotate, encode and compress; the state of a partial refresh |
| `dither` | Turn a photo into dots of a few inks. A port of epaper-dithering, compared with version 7.1.0 |
| `screen` | Draw [status screens](screen.md) |

For special work:

| Package | What it does |
|---|---|
| `advert` | Read the Bluetooth message of a display: buttons, battery, sensors |
| `palettes` | The inks of each panel, measured and ideal |
| `icc` | Convert the color profile of a photo to sRGB |
| `opendisplaytest` | A display in software, for tests |
| `devicelock` | A lock, so that two programs on one computer do not use one display at the same time |
| `payload` | The data of LED, buzzer, version and identity commands |
| `protocol` | The bytes of each command and reply |

The [package reference](https://pkg.go.dev/github.com/cr2007/go-opendisplay) lists every function.

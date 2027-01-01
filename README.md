<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://github.com/cr2007/go-opendisplay/raw/main/docs/img/banner-dark.png">
    <img src="https://github.com/cr2007/go-opendisplay/raw/main/docs/img/banner-light.png" alt="go-opendisplay: pictures over Bluetooth LE, in your panel's own inks. One picture, dithered by the library into six e-paper palettes." width="100%">
  </picture>
</p>

go-opendisplay is a Go library and a command-line tool (CLI) for OpenDisplay e-paper displays over Bluetooth LE.
It is a port of [py-opendisplay](https://github.com/OpenDisplay/py-opendisplay).

[![Go Reference](https://pkg.go.dev/badge/github.com/cr2007/go-opendisplay.svg)](https://pkg.go.dev/github.com/cr2007/go-opendisplay)
[![CI](https://github.com/cr2007/go-opendisplay/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/cr2007/go-opendisplay/actions/workflows/test.yml)
[![Release](https://img.shields.io/github/v/release/cr2007/go-opendisplay)](https://github.com/cr2007/go-opendisplay/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

> [!WARNING]
> This library is experimental. The OpenDisplay firmware still changes while this library is
> written, and a firmware update can change the protocol. Use the latest release of this library,
> and update it often.

- The CLI is one static binary with no runtime dependencies.
- Golden tests compare the image pipeline and the protocol bytes with py-opendisplay.
- The CLI sends partial refreshes, holds a link between commands and previews the dither in the terminal.

## Supported displays

- Tested: one 800x480 black and white display with OpenDisplay firmware 2.27.1 and encryption on.
- Other sizes, colors and boards can work, but nobody has checked them.
- Firmware 3.x sessions and claim are built, but checked only against reference vectors.
- Hosts: Linux (tested on hardware), macOS and Windows (CI builds and unit tests only).

## Install

CLI with Homebrew, on macOS or Linux:

```sh
brew install cr2007/tap/go-opendisplay          # builds from source
brew install --cask cr2007/tap/go-opendisplay   # the release binary
```

The formula needs no setup on Linux. On macOS it needs the Xcode command line tools
(`xcode-select --install`); the cask needs no build tools. To use the short name
`go-opendisplay`, first run `brew tap cr2007/tap` and `brew trust cr2007/tap`.

CLI with Go:

```sh
go install github.com/cr2007/go-opendisplay/cmd/opendisplay@latest
```

Library:

```sh
go get github.com/cr2007/go-opendisplay@latest
```

On Linux the tool uses BlueZ over D-Bus. A build for macOS needs cgo (the Xcode command line tools).
Each [release](https://github.com/cr2007/go-opendisplay/releases) has binaries for Linux, macOS and
Windows (amd64 and arm64), with `checksums.txt` and a build provenance attestation.
To check a download, run `gh attestation verify <file> --repo cr2007/go-opendisplay`.

To uninstall, remove the program file (for `go install`: `opendisplay` in `$(go env GOPATH)/bin`), the
[completion file](docs/cli.md#shell-completion) and the folder `~/.config/go-opendisplay`. **This folder holds your keys.**
Keep a copy: without its key, no command opens an encrypted display until a factory reset.

## Quick start: CLI

1. Find your display.

   ```console
   $ opendisplay scan
   NAME      ADDRESS    RSSI  BATTERY (mV)  TEMP (C)
   OD123456  <address>  <dBm>  <mV>         <temp>
   ```

2. For an encrypted display, save the key. [docs/cli.md](docs/cli.md#encryption-key-firmware-2x) gives the file name and mode.
3. Read the display.

   ```sh
   opendisplay info                      # device, display, power and hardware
   ```

4. Send an image.

   ```console
   $ opendisplay upload -fit cover photo.jpg
   Done in <t> (connect <t>, prepare <t>, send <t>, refresh <t>)
   ```

Commands: `scan`, `info`, `upload`, `preview`, `render-demo`, `shell`, `serve`, `buzz`, `volume`,
`export-config`, `backup-config`, `write-config`, `claim`, `rotate-key`, `unclaim`, `reboot`, `sleep`, `raw`,
`completion`. Run `opendisplay help COMMAND` to see the flags and examples of a command.

## Quick start: library

This program sends `photo.png` to your display.

```go
package main

import (
	"context"
	"image"
	_ "image/png"
	"log"
	"os"

	"github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

func main() {
	if err := run(context.Background(), "photo.png"); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	img, _, err := image.Decode(file)
	if err != nil {
		return err
	}

	// "" finds the display of your only key file, else the only display in range.
	dev, _, err := ble.Open(ctx, "", "")
	if err != nil {
		return err
	}
	defer dev.Close()

	cfg, err := dev.Config()
	if err != nil {
		return err
	}
	caps, err := cfg.Capabilities()
	if err != nil {
		return err
	}
	data, _, err := opendisplay.Prepare(img, opendisplay.TargetFor(caps),
		opendisplay.PrepareOptions{Fit: imaging.FitContain, Dither: dither.DefaultOptions()})
	if err != nil {
		return err
	}
	frame := opendisplay.Frame{Data: data, Compressed: imaging.Compress(data)}
	return dev.Send(frame, opendisplay.UploadOptionsFor(cfg.Displays[0]))
}
```

While other key files exist, the display must have a key file, or you give its address to `ble.Open`.
After `ErrDisconnected` or `ErrSessionLost`, close the device and call `ble.Open` again.
[docs/library.md](docs/library.md) covers buttons and the packages.

## Links

[All pages](docs/README.md), in groups. The most used ones:

- [Command line](docs/cli.md): find a command, select a display, settings files, preview, shell, serve and key files.
- [Library](docs/library.md): send only the change, read buttons, test without a display, and the packages.
- [Partial refresh](docs/partial-refresh.md): send only the changed pixels.
- [Status screens](docs/screen.md): paint 1-bit dashboards without a browser.
- [Tested hardware](docs/hardware.md): what ran on a real display, and how to report yours.
- [Parity with py-opendisplay](docs/python-parity.md): what is ported and what is not.
- [Go and Python compared](docs/go-python.md): measured speed, memory and size.
- [Benchmarks](docs/benchmarks.md): full tables, method and caveats.
- [Testing](docs/testing.md): how correctness is checked.
- [Versions](docs/versions.md): how releases get their numbers.
- [Roadmap](docs/roadmap.md): done and planned work.
- [Design decisions](docs/adr/README.md): the reasons behind the code.

## Status and support

The library is experimental. A 0.y.z version has no compatibility promise.
If you use a display that is not in the tested list,
[open a device report](https://github.com/cr2007/go-opendisplay/issues/new?template=device-report.yml).

## License

MIT. See [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

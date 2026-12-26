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

## License

MIT. See `LICENSE` and `THIRD_PARTY_NOTICES.md`.

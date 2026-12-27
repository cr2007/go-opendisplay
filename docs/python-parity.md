# Parity with py-opendisplay

The Go code is compared with py-opendisplay 8.16.0 (13 December 2026). The [roadmap](roadmap.md) lists each open
item.

| Area | State |
|------|-------|
| BLE scan, connect, advertisement parsing | Ported |
| Firmware 2.x encryption (0x0050 handshake, AES-CCM) | Ported |
| Settings: read, write, clear | Ported |
| Settings files (JSON) | Ported. Each program reads the files of the other one, with the old and the new setting names |
| Image pipeline (fit, rotate, all dither modes, DBS, tone, gamut, palettes, encoders) | Ported |
| Upload: direct write, compressed, pipe with selective repeat | Ported |
| Reboot, deep sleep, power off, LED, buzzer, MSD, ident, raw | Ported (library), partly in CLI |
| Partial updates | `upload -state FILE`, `Device.Update` (pipe 0x80 only) |
| ICC profile conversion | Ported for RGB matrix profiles (package `icc`); lookup table and CMYK profiles are skipped with a warning |
| Firmware 3.x: SEC2 sessions, claim, key rotation, unclaim | Ported, checked against the reference vectors only. The test on a display is pending an update to firmware 3.x |
| Firmware 3.x: drive modes, migration, setup | Not yet: pending an update of the test display to firmware 3.x |
| LAN transport (TCP, TLS-PSK) | Not yet: needs a display with Wi-Fi on |
| Firmware updates (SMP, Silabs OTA) | Not yet: SMP is pending an update to firmware 3.x, Silabs OTA needs a BG22 board |
| NFC endpoint | Not yet: pending an update to firmware 3.x, and needs a board with NFC |

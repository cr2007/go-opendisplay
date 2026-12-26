# Parity with py-opendisplay 8.2.0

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

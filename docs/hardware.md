# Tested hardware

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

## Report another display

If you use a display that is not in the table, please
[open a device report](https://github.com/cr2007/go-opendisplay/issues/new?template=device-report.yml),
also when everything works. Include the output of `opendisplay info`. Remove the MAC address and
the device name first, and never post your encryption key.

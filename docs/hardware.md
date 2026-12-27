# Tested hardware

This port is tested on **one** display. Other displays may work, but nobody has checked them.

| Item | Tested |
|---|---|
| Display | one OpenDisplay e-paper display: 800 x 480, black and white (MONO), passive buzzer, SHT40 sensor, battery |
| Firmware | OpenDisplay 2.27.1, encryption on |
| Host | Linux x86_64, BlueZ 5.85 |

These commands ran on it:

| Command | What was tested |
|---|---|
| `info`, `reboot` | works |
| `upload` | with encryption; with `-state`, also the partial refresh |
| `buzz` | tones, melodies, and long melodies that need more than one message |
| `volume` | read, then `-set` from 10% back to 50% |
| `sleep` | the settings of this display do not allow it, and the CLI says so |
| `shell` | with a terminal, and with commands from a pipe |
| `serve` | cancel, a long wait, and a new connection after a planned and an unplanned drop |
| `preview` | with text blocks: send the full picture, then only the change |

The library test on the display reads and writes the settings, and detects a lost connection.

## Not tested on a real display

- color and 4-gray panels, other sizes and other panel types;
- other boards and chips (for example nRF52 based displays);
- firmware 3.x;
- Windows and macOS at runtime (CI only builds and runs the unit tests; the macOS build needs cgo);
- a partial refresh of one box (this display takes only the whole panel, `full frame only`);
- the LED commands.

## Report another display

If you use a display that is not in the table, please
[open a device report](https://github.com/cr2007/go-opendisplay/issues/new?template=device-report.yml),
also when everything works. Include the output of `opendisplay info`. Remove the MAC address and
the device name first, and never post your encryption key.

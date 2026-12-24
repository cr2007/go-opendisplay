# 10. Config format and Config Builder JSON

- Status: accepted
- Date: 2026-12-04

## Context

The device config is a list of packets in the packed little-endian firmware layouts. Users edit it as Open Display Config Builder JSON. `config/json.go` ports py-opendisplay `models/config_json.py`, so a file that one client reads, the other reads the same way. The firmware facts are from firmware 2.27.1.

## Decision

### Binary format

1. **Structs as the wire.** The packet structs mirror the firmware layouts field by field, so `encoding/binary` reads and writes them. A packet whose Go fields differ from the wire layout uses `wireCodec`. Only fixed-size types reach `encodeLE`, and the callers of `decodeLE` check the length first.
2. **As the Python parser.** `ParseTLV` ignores one trailing byte. `cString` decodes a NUL-padded buffer up to the first NUL as Python `decode("utf-8", errors="replace")`: each maximal invalid subpart becomes one U+FFFD (Unicode 3.9, as CPython). `parseDisplayMode` decodes ASCII with `errors="replace"`. `InputFlags` is `pins_used`: one bit per input pin.
3. **Firmware save.** The firmware saves the config bytes as they are, reloads them and clears the session (`communication.cpp:555-603`, `204-216`; `config_parser.cpp:151-200`). So the same bytes give the same config, and the next command must authenticate again. A Reboot on the old session still restarts the display: firmware 2.27.1 with encryption passed `TestHardwareRebootAfterWriteConfig` on 2026-12-06, so `setVolume` needs no new session. The firmware skips bytes 0 and 1 and takes the packets in any order (`config_parser.cpp:367-376`). `Serialize` zeroes the length field and sorts the packets, so tests compare parsed configs, not bytes. With more than 4 instances of a packet type, `Serialize` drops some (`maxInstances`), so only a second round trip is stable.

### JSON

4. **Same text.** `ExportJSON` writes the text of Python `json.dumps(indent=2)`; `pyQuote` quotes as `ensure_ascii=True` does.
5. **Same reading rules.** `pyInt` ports `_parse_int`: an integer, or a string in decimal or `0x` hex. `pyIntID` ports `int(packet["id"])`: a number truncates, a string reads decimal only. `pyStr` ports `str(value)` for JSON scalars. `bits` requires the range that `struct.pack` and `int.to_bytes` require, and `mask8` masks with `& 0xFF` where Python does. `hexInto` ports `_parse_hex_bytes`: truncate or pad with zeros. `pyFromHex` ports `bytes.fromhex`, with the CPython error text. `reprJSON` formats a value as Python `repr` of the `json.loads` result, with keys in their order. Error messages match the Python text; `checkErr` allows only the lower-case start of Go errors. A value that does not fit its wire field fails in `ImportJSON`; Python fails later, in `serialize_config`.
6. **Bad key.** Python turns a bad hex key into zeros and pads or cuts a key to 16 bytes. Then a typo turns encryption off, and a short key gives a weak key, with no error. `ImportJSON` differs from Python here: it refuses a key that is not empty and not 16 bytes of hex (2026-12-10). An empty key, null, false or 0 still gives the zero key. The CLI also refuses encryption with an all-zero key (`readConfigFile`). The error text never holds the key. The oracle goldens use only keys that both accept.

A string that is longer than its field is also an error (2026-12-23): the Wi-Fi `ssid`, `password` and `server_url`, and the strings of packet 0x2C. Python cuts it with no error (`config_json.py`). Then the write succeeds and the display cannot join the Wi-Fi. A string of exactly the field size fits, with no NUL. A field with bytes that are not UTF-8 reads as U+FFFD (item 2), which is longer. An import of such an export can fail; the user then edits the string. The oracle goldens use only strings that both accept.
7. **No inline field formatters (2026-12-24).** `dec`, `hx`, `hx2` and `hexBytes` have `//go:noinline`. `ExportJSON` calls them in about 140 places of its field table, and the compiler inlined each call. With the directive, the compile of package config took 1.585-1.602 G to 1.317-1.318 G instructions (-17 %) and 86.5-87.5 MB to 77.7-78.0 MB max RSS (3 runs each, Go 1.27.5). The export stays byte-equal to the goldens (`TestGolden`). An export runs once for each command, so the extra calls cost no visible time.

## Consequences

- A change in `config_json.py` means a new oracle run (`tools/oracle`) and a check of this port.

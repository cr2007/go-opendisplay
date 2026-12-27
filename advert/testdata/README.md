# Golden files for advert and payload

The Python oracle makes these files. Do not edit them by hand.

## Regenerate

    cd tools/oracle && uv run gen_advert.py

The script uses py-opendisplay 8.16.0 (pinned in tools/oracle/uv.lock).
It uses a fixed random seed (2446), so the output is the same each run.

## Files

- `advert/testdata/advert_golden.json` (this folder)
- `payload/testdata/payload_golden.json`

Each file is one compact JSON object. All byte strings are lowercase hex.

## advert_golden.json

| Key | Cases | Entry |
|---|---|---|
| `adverts` | 1298 | `input` (MSD hex), `result` (parse result) or `error` |
| `sht40` | 515 | `input` (hex of a 3-byte block), `result` (reading or null) |
| `battery` | 2737 | `mv`, `chemistry`, `result` (percent or null) |

The `adverts` inputs come from the Python tests and from synthetic edge
cases: legacy and v1 payloads, with and without the company ID, bad
lengths, bad legacy prefix, all status bit combinations, unconfigured
(all 0xFF) data, and random v1 data.

An `adverts` result has these fields: `battery_mv`, `temperature_c`,
`loop_counter`, `format_version`, `reboot_flag`, `connection_requested`,
`session_required`, `claim_mode`, `awaiting_claim`, `unconfigured`,
`dynamic_data`, `raw_data`, `button_events`, `touch` and `sht40`.
Status flags are null for a legacy payload. `touch` and `sht40` map a
start byte (-1 to 8) to a decoded block, or null when none.

## payload_golden.json

| Key | Cases | Content |
|---|---|---|
| `led` | 215 build, 204 parse | config fields with the 12 output bytes, and parse inputs |
| `buzzer` | hz 25008, ms 1411, note 361, melody 213, single tone 6 | input and result or error |
| `firmware_version` | 10 | `input` hex, `result` or `error` |
| `ident` | 9 | READ_IDENT reply hex, `result` or `error` |

An entry with `"error": true` means Python raised. Go must return an error.

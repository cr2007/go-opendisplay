# config golden files

Python py-opendisplay 8.16.0 made these files. Do not edit them by hand.

Regenerate from the repo root:

    cd tools/oracle && uv run gen_config.py

The script deletes every file in this directory first, except `src/`, this file and `json_fields.golden`.
It writes 35 cases. All encryption keys are fake (bytes 00..0f, ff, or zero).

## File layout

Each bytes case `<name>` can have these files:

- `<name>.input.bin`: raw CONFIG_READ bytes. Format: `[length:2][version:1][packets][crc:2 LE]`.
- `<name>.serialized.bin`: `serialize_config(parse_config_response(input))`.
  Format: `[0x0000][version][packets][crc:2 LE]`. The CRC is CRC-16/CCITT-FALSE, with the two length bytes counted as zero.
- `<name>.export.json`: `config_to_json` of the parsed config, `indent=2`.
  The `exported_at` field is fixed to `2026-01-01T00:00:00.000Z`.
- `<name>.json_roundtrip.bin`: `serialize_config(config_from_json(export.json))`.

Each import case `<name>` has these files:

- `<name>.import.json`: a hand-written Config Builder JSON.
- `<name>.import.bin`: `serialize_config(config_from_json(import.json))`. The file is absent when the import fails.

Other files:

- `cases.json`: list of `{name, kind, ...}`. `kind` is `bytes` or `import`.
  Optional keys: `require_display` (bool), `parse_error`, `import_error`. An error key holds the Python message.
- `drive_views.json`: the drive views of py-opendisplay (`display_modes`, `display_luts`, `display_calibrations`, `display_panels`, `action_table`, `display_controllers`)
  for three packet sets: the `drive_packets` case, the `bg22_fixture` case and `distinct`, which has a different byte in every field.
  Each set has its input `packets` and the expected views. `TestDriveViewsMatchPython` reads it.
- `src/old_names.json`: the `edge_values` export of py-opendisplay 8.2.0, with the setting names from before 8.3.0.
- `src/bg22_alpha_drive_packets.bin`: fixture copied from py-opendisplay tests (key zeroed upstream).

A file is absent when Python failed at that step. See the error keys in `cases.json`.

## JSON format

- Top level: `version`, `minor_version` (always 1 on export), `packets`, `exported_at`, `exported_by`.
- Optional top level keys: `length_prefixed_packets` (`[{number, id, body}]`, `id` is a decimal string, `body` is `0x` hex),
  `findmy_config_raw` (`0x` hex of whole 130-byte packets), `unparsed_tail` (`0x` hex).
- Each packet: `{id, name, fields}`. `id` is a decimal string (for example "32" for 0x20).
- Field values are decimal strings, `0x` hex strings, or text. Reserved fields are `0x` hex.
- Packet 0x27 exports `encryption_key` as plain hex. Test data holds fake keys only.

## Cases

Bytes: minimal, full, edge_values, version_zero, five_displays_truncated, four_sensors,
drive_packets, findmy, findmy_twice, unknown_tail, everything_kept, bwry_code_map,
bg22_fixture, legacy_wifi_65, out_of_order, duplicate_key, trailing_byte, truncated_lp,
lp_header_cut, no_display_allowed (parse with require_display false), no_display_rejected,
missing_power, truncated_display, too_short, tlv_too_short.

The last five have a `parse_error` (no_display_allowed fails only on JSON import).

Import: builder_lenient, old_names, new_name_wins, missing_display, empty, bad_findmy, bad_tail, bad_lp_range,
bad_lp_missing, bad_reserved_hex. The first three have no `import_error`.

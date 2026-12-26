# prepare golden files

Python oracle output for `opendisplay.device.imaging.prepare_image`
(py-opendisplay 8.16.0, epaper-dithering 7.1.0).

Regenerate from `tools/oracle`:

    uv run gen_prepare.py

The script rewrites `inputs/`, `out/` and `cases.json`. The output is deterministic.

## Layout

- `cases.json`: the `inputs` table and the `cases` list.
- `inputs/<name>.raw`: source pixels, row-major, no padding. 3 bytes per pixel for RGB, 4 for RGBA.
- `inputs/<name>.json`: header with `width`, `height`, `mode` ("RGB" or "RGBA").
- `out/<case>.data`: uncompressed `image_data` (first return value).
- `out/<case>.idx`: dithered image as palette indexes, 1 byte per pixel, row-major,
  panel size (`capabilities.width` x `capabilities.height`).

## cases.json

Each case holds: `name`, `case` (panel id), `input`, `capabilities`
(`width`, `height`, `color_scheme`, `rotation`, `bwry_codes`), `panel_ic_type`
(null means none), `params`, and `image_data` / `index` (`file`, `len`, `sha256`).

`params`: `fit` (contain, cover, stretch, crop), `rotate` (source rotation in degrees,
added to `capabilities.rotation`), `dither_mode`, `tone`, `gamut`,
`use_measured_palettes`, `compress` (always true), `serpentine` (always true).
All other arguments keep the Python defaults.

## Compressed bytes

Compressed bytes are not stored. Go uses a different zlib encoder.
The script asserts `zlib.decompress(compressed, 9) == image_data` for every case.

## Panel sizes

Panel sizes are smaller than the real panels but keep the same aspect ratio.

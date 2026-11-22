# Dither goldens

Made by `tools/oracle/gen_dither.py` with epaper-dithering 7.0.1 (Python binding over the Rust core).
The output is deterministic. Two runs give the same `golden.bin`.

Regenerate:

    cd tools/oracle && uv run gen_dither.py

The script also writes `palettes/testdata/`.

## Files

- `cases.json`: the case list. One JSON object.
- `golden.bin`: all expected outputs, joined in case order.
- `images/<name>.rgb`: input images. Raw RGB, 3 bytes per pixel, row-major, no header.
- `palettes/<name>.json`: the 10 palette files from py-opendisplay (`epaper-palette` version 1).

## cases.json

Top-level keys:

- `epaper_dithering`: library version string.
- `images`: map of image name to `{width, height}`.
- `palettes`: map of file name to `{measured, preview_rgb, inks}`.
  `preview_rgb` is a list of `[r,g,b]`, one per entry (Python `preview_rgb()`).
  `inks` maps ink name to entry index.
- `cases`: list of case objects.

Case object:

- `id`: unique name.
- `category`: `matrix`, `options` or `dbs`.
- `image`: key in `images`.
- `palette`: key in `palettes`.
- `options`: all options, with Python defaults filled in.
  Keys: `mode` (snake_case), `serpentine`, `exposure`, `saturation`, `shadows`, `highlights`,
  `tone`, `gamut`, `anchor`, `snap`, `dbs`.
  `dbs` is `null`, or `{max_passes, viewing_distance_cm?, ppi?}`.
  Missing DBS keys use the defaults 40.0 and 127.0.
- `offset`, `length`: byte range in `golden.bin`.
  `length` is width x height.
  Each byte is the palette index of one pixel, row-major.
- `sha256`: hex digest of that range.

Go must match every byte. Cases in category `dbs` can be skipped until DBS is ported.

## Parameter matrix

- Images: `grad37x23`, `ramps64x48`, `noise33x17` (odd width), `inks37x23` (exact ink colours mixed in),
  `small24x16` (DBS only).
- Palettes: all 10 files.
- Modes: none, burkes, ordered, floyd_steinberg, atkinson, stucki, sierra, sierra_lite,
  jarvis_judice_ninke, dizzy.

Category `matrix` (800 cases): every palette x every mode x serpentine on/off x 4 images.
All other options are default. Id form: `matrix/<palette>/<mode>/<s|r>/<image>`.

Category `options` (765 cases): 17 variants x 5 palettes
(ideal_bwr, ideal_bwgbry, spectra6_7in3_v2, ideal_grayscale_16, ep397yr_bwry)
x modes burkes, ordered, dizzy x images ramps64x48, noise33x17, inks37x23.
Variants:

- tone 0.5, tone 1
- gamut 0.5, gamut 1
- exposure 0.6, exposure 1.7
- saturation 0, 0.5, 1.8
- shadows 0.5, shadows 1, highlights 0.5, highlights 1
- all: exposure 1.3, saturation 0.7, shadows 0.4, highlights 0.3, tone 0.6, gamut 0.8
- noanchor, nosnap, noanchor_nosnap

Category `dbs` (12 cases): palettes ideal_bwr, spectra6_7in3_v2, ideal_grayscale_4
x two DBS parameter sets x images small24x16, inks37x23. Mode is burkes.

Not covered: RGBA compositing (a separate Python step), the Rust `Palette` JSON writer.

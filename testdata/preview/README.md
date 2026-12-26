# preview golden files

Python oracle output for `opendisplay.device.imaging.preview_image`
(py-opendisplay 8.16.0). Regenerate from `tools/oracle`:

    uv run gen_preview.py

- `cases.json`: panel size, color scheme, display rotation, source rotate, and the preview file.
- `<case>.rgb`: preview pixels, row-major, 3 bytes per pixel (RGB).
- Source image: `testdata/prepare/inputs/text`. Fit is contain, dither is burkes.
- Cases: MONO 200x120 and BWRY 96x72, display rotation 0, 90, 180, 270, source rotate 0 and 90.

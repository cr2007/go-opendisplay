"""Generate golden files for the Go Preview function (testdata/preview).

Run from this directory:
  uv run gen_preview.py

Function under test: opendisplay.device.imaging.preview_image.
Source image: testdata/prepare/inputs/text (130x60, not square).
"""

from __future__ import annotations

import hashlib
import json
import logging
import shutil
from pathlib import Path

from epaper_dithering import DitherMode
from PIL import Image

from opendisplay.device.imaging import preview_image, prepare_image
from opendisplay.models.capabilities import DeviceCapabilities
from opendisplay.models.enums import ColorScheme, FitMode, Rotation

logging.disable(logging.WARNING)
ROOT = Path(__file__).resolve().parents[2] / "testdata"
OUT = ROOT / "preview"
PANELS = [("mono", ColorScheme.MONO, 200, 120), ("bwry", ColorScheme.BWRY, 96, 72)]


def main() -> None:
    shutil.rmtree(OUT, ignore_errors=True)
    OUT.mkdir(parents=True)
    hdr = json.loads((ROOT / "prepare/inputs/text.json").read_text())
    src = Image.frombytes(hdr["mode"], (hdr["width"], hdr["height"]), (ROOT / "prepare/inputs/text.raw").read_bytes())
    cases = []
    for pid, scheme, w, h in PANELS:
        for rot in (0, 90, 180, 270):
            for rotate in (0, 90):
                caps = DeviceCapabilities(width=w, height=h, color_scheme=scheme, rotation=rot)
                _, _, processed = prepare_image(
                    src, capabilities=caps, dither_mode=DitherMode.BURKES, compress=False, fit=FitMode.CONTAIN, rotate=Rotation(rotate)
                )
                prev = preview_image(processed, capabilities=caps, rotate=Rotation(rotate))
                assert prev.mode == "RGB"
                rgb = prev.tobytes()
                name = f"{pid}_d{rot}_r{rotate}"
                (OUT / f"{name}.rgb").write_bytes(rgb)
                cases.append(
                    {
                        "name": name,
                        "input": "text",
                        "width": w,
                        "height": h,
                        "color_scheme": scheme.name,
                        "display_rotation": rot,
                        "rotate": rotate,
                        "preview": {"file": f"{name}.rgb", "width": prev.width, "height": prev.height, "sha256": hashlib.sha256(rgb).hexdigest()},
                    }
                )
    (OUT / "cases.json").write_text(json.dumps({"cases": cases}, indent=1) + "\n")
    (OUT / "README.md").write_text(
        """# preview golden files

Python oracle output for `opendisplay.device.imaging.preview_image`
(py-opendisplay 8.16.0). Regenerate from `tools/oracle`:

    uv run gen_preview.py

- `cases.json`: panel size, color scheme, display rotation, source rotate, and the preview file.
- `<case>.rgb`: preview pixels, row-major, 3 bytes per pixel (RGB).
- Source image: `testdata/prepare/inputs/text`. Fit is contain, dither is burkes.
- Cases: MONO 200x120 and BWRY 96x72, display rotation 0, 90, 180, 270, source rotate 0 and 90.
"""
    )
    print(len(cases), "cases", sum(f.stat().st_size for f in OUT.iterdir()), "bytes")


if __name__ == "__main__":
    main()

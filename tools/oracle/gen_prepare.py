"""Generate golden files for the Go prepare pipeline (testdata/prepare).

Run from this directory:
  uv run gen_prepare.py

Writes ../../testdata/prepare. See README.md there for the file formats.
Function under test: opendisplay.device.imaging.prepare_image.
"""

from __future__ import annotations

import hashlib
import json
import logging
import shutil
import zlib
from pathlib import Path

import numpy as np
from epaper_dithering import DitherMode
from PIL import Image

from opendisplay.device.imaging import prepare_image
from opendisplay.models.capabilities import DeviceCapabilities
from opendisplay.models.enums import ColorScheme, FitMode, Rotation

logging.disable(logging.WARNING)  # firmware warnings are expected noise
OUT = Path(__file__).resolve().parents[2] / "testdata" / "prepare"

# Panel sizes keep the aspect ratio of the real sizes but stay small.
# (id, scheme, width, height, panel_ic_type, caps_rotation, bwry_codes)
CASES = [
    ("mono_a", ColorScheme.MONO, 200, 120, 0x003B, 0, None),
    ("mono_b", ColorScheme.MONO, 72, 32, None, 90, None),
    ("bwr", ColorScheme.BWR, 96, 72, None, 90, None),
    ("bwy", ColorScheme.BWY, 64, 64, None, 0, None),
    ("bwry_default", ColorScheme.BWRY, 96, 72, None, 0, None),
    ("bwry_codemap", ColorScheme.BWRY, 96, 72, None, 0, (2, 0, 3, 1)),
    ("gray4", ColorScheme.GRAYSCALE_4, 64, 96, 0x0008, 0, None),
    ("bwgbry", ColorScheme.BWGBRY, 120, 72, None, 0, None),
    ("seven_color", ColorScheme.SEVEN_COLOR, 76, 56, None, 0, None),
    ("gray16", ColorScheme.GRAYSCALE_16, 32, 24, None, 0, None),
]
FIT_CASE = "mono_a"  # all four fit modes
ROTATE_CASE = "mono_a"  # rotate 0 and 90
TONE_CASE = "bwr"
MEASURED_CASE = "bwgbry"
DITHERS = [DitherMode.BURKES, DitherMode.FLOYD_STEINBERG, DitherMode.NONE, DitherMode.ORDERED]


def make_images() -> dict[str, Image.Image]:
    # Sizes differ in aspect from every panel, so each fit mode must resize.
    w, h = 150, 90
    y, x = np.mgrid[0:h, 0:w]
    grad = np.stack([x * 255 // (w - 1), y * 255 // (h - 1), (x + y) * 255 // (w + h - 2)], -1).astype(np.uint8)

    w, h = 90, 140
    y, x = np.mgrid[0:h, 0:w]
    rgba = np.zeros((h, w, 4), np.uint8)
    rgba[..., 0] = 255 - x * 255 // (w - 1)
    rgba[..., 1] = (y * 3) % 256
    rgba[..., 2] = 80 + (x * 2) % 160
    rgba[..., 3] = np.where((x // 15 + y // 20) % 3 == 0, 0, np.where(x < w // 2, 255, 128))

    w, h = 130, 60
    y, x = np.mgrid[0:h, 0:w]
    text = np.full((h, w, 3), 255, np.uint8)
    on = ((x // 3) % 4 == 0) & ((y // 6) % 3 != 2)  # stems
    on |= (y % 20 < 2) | (x % 40 < 2)  # rules
    text[on] = 0
    text[(x - 100) ** 2 + (y - 30) ** 2 < 200] = (200, 0, 0)

    return {
        "grad": Image.fromarray(grad, "RGB"),
        "alpha": Image.fromarray(rgba, "RGBA"),
        "text": Image.fromarray(text, "RGB"),
    }


def sha(b: bytes) -> str:
    return hashlib.sha256(b).hexdigest()


def main() -> None:
    for sub in ("inputs", "out"):
        shutil.rmtree(OUT / sub, ignore_errors=True)
    (OUT / "inputs").mkdir(parents=True)
    (OUT / "out").mkdir()

    images = make_images()
    inputs = {}
    for name, im in images.items():
        raw = im.tobytes()
        (OUT / "inputs" / f"{name}.raw").write_bytes(raw)
        hdr = {"width": im.width, "height": im.height, "mode": im.mode}
        (OUT / "inputs" / f"{name}.json").write_text(json.dumps(hdr) + "\n")
        inputs[name] = {**hdr, "raw": f"inputs/{name}.raw", "header": f"inputs/{name}.json", "sha256": sha(raw)}

    base = {"fit": "contain", "rotate": 0, "dither": "burkes", "tone": 0.0, "gamut": 0.0, "measured": True}
    combos = []  # (case, image, overrides)
    for cid, *_ in CASES:
        for img in images:
            for d in DITHERS:
                combos.append((cid, img, {"dither": d.value}))
    for img in images:
        for d in DITHERS:
            for fit in FitMode:
                if fit != FitMode.CONTAIN:
                    combos.append((FIT_CASE, img, {"fit": fit.name.lower(), "dither": d.value}))
            combos.append((ROTATE_CASE, img, {"rotate": 90, "dither": d.value}))
        combos.append((TONE_CASE, img, {"tone": 1.0, "gamut": 1.0}))
        combos.append((MEASURED_CASE, img, {"measured": False}))

    cdefs = {c[0]: c for c in CASES}
    cases = []
    for n, (cid, img, ov) in enumerate(combos):
        _, scheme, w, h, ic, caprot, codes = cdefs[cid]
        p = {**base, **ov}
        caps = DeviceCapabilities(width=w, height=h, color_scheme=scheme, rotation=caprot, bwry_codes=codes)
        data, comp, dithered = prepare_image(
            images[img],
            capabilities=caps,
            use_measured_palettes=p["measured"],
            panel_ic_type=ic,
            dither_mode=DitherMode(p["dither"]),
            compress=True,
            tone=p["tone"],
            gamut=p["gamut"],
            fit=FitMode[p["fit"].upper()],
            rotate=Rotation(p["rotate"]),
        )
        assert comp is not None and zlib.decompress(comp, 9) == data
        idx_arr = np.asarray(dithered)
        assert idx_arr.shape == (h, w), (cid, idx_arr.shape)
        idx = idx_arr.astype(np.uint8).tobytes()
        name = f"{n:03d}_{cid}_{img}_{p['fit']}_r{p['rotate']}_{p['dither']}"
        if p["tone"] or p["gamut"]:
            name += "_tg"
        if not p["measured"]:
            name += "_nomeas"
        (OUT / "out" / f"{name}.data").write_bytes(data)
        (OUT / "out" / f"{name}.idx").write_bytes(idx)
        cases.append(
            {
                "name": name,
                "case": cid,
                "input": img,
                "capabilities": {
                    "width": w,
                    "height": h,
                    "color_scheme": scheme.name,
                    "rotation": caprot,
                    "bwry_codes": list(codes) if codes else None,
                },
                "panel_ic_type": ic,
                "params": {
                    "fit": p["fit"],
                    "rotate": p["rotate"],
                    "dither_mode": p["dither"],
                    "tone": p["tone"],
                    "gamut": p["gamut"],
                    "use_measured_palettes": p["measured"],
                    "compress": True,
                    "serpentine": True,
                },
                "image_data": {"file": f"out/{name}.data", "len": len(data), "sha256": sha(data)},
                "index": {"file": f"out/{name}.idx", "len": len(idx), "sha256": sha(idx)},
            }
        )

    (OUT / "cases.json").write_text(json.dumps({"inputs": inputs, "cases": cases}, indent=1) + "\n")
    total = sum(f.stat().st_size for f in OUT.rglob("*") if f.is_file())
    print(f"{len(cases)} cases, {total} bytes")


if __name__ == "__main__":
    main()

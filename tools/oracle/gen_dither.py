"""Generate golden files for the Go dither and palettes packages.

Run from this directory:
  uv run gen_dither.py

Writes dither/testdata/ and palettes/testdata/. See dither/testdata/README.md
for the file formats.
"""

from __future__ import annotations

import hashlib
import json
import shutil
from importlib.resources import files
from pathlib import Path

import numpy as np
from epaper_dithering import DbsParams, DitherMode, DitherOptions, dither_image
from PIL import Image

from opendisplay import display_palettes as dp
from opendisplay.device.imaging import _BWRY_IDENTITY
from opendisplay.models.enums import ColorScheme

ROOT = Path(__file__).resolve().parents[2]
DITHER_OUT = ROOT / "dither" / "testdata"
PAL_OUT = ROOT / "palettes" / "testdata"

PALETTE_NAMES = sorted(p.name for p in files("opendisplay").joinpath("palettes").iterdir() if p.name.endswith(".json"))
MODES = [m.value for m in DitherMode]  # all ten names, snake_case


def make_images() -> dict[str, tuple[int, int, np.ndarray]]:
    imgs: dict[str, tuple[int, int, np.ndarray]] = {}

    w, h = 37, 23
    y, x = np.mgrid[0:h, 0:w]
    a = np.zeros((h, w, 3), np.uint8)
    a[..., 0] = x * 255 // (w - 1)
    a[..., 1] = y * 255 // (h - 1)
    a[..., 2] = (x + y) * 255 // (w + h - 2)
    imgs["grad37x23"] = (w, h, a)

    w, h = 64, 48
    y, x = np.mgrid[0:h, 0:w]
    a = np.zeros((h, w, 3), np.uint8)
    t = x * 255 // (w - 1)
    band = y // 6  # 8 bands of 6 rows
    bands = [
        lambda t: (t, t, t),
        lambda t: (t, 0 * t, 0 * t),
        lambda t: (0 * t, t, 0 * t),
        lambda t: (0 * t, 0 * t, t),
        lambda t: (t, t, 0 * t),
        lambda t: (0 * t, t, t),
        lambda t: (t, 0 * t, t),
        lambda t: (t, 255 - t, (t * 3) % 256),
    ]
    for b, fn in enumerate(bands):
        r, g, bl = fn(t)
        m = band == b
        a[..., 0][m] = r[m]
        a[..., 1][m] = g[m]
        a[..., 2][m] = bl[m]
    imgs["ramps64x48"] = (w, h, a)

    w, h = 33, 17  # odd width
    rng = np.random.default_rng(20260322)
    imgs["noise33x17"] = (w, h, rng.integers(0, 256, (h, w, 3), dtype=np.uint8))

    # Gradient with exact ink nominals scattered in, to exercise snap.
    w, h = 37, 23
    _, _, base = imgs["grad37x23"]
    a = base.copy()
    nominals = sorted(
        {
            tuple(e.nominal)
            for n in PALETTE_NAMES
            for e in dp.load_palette_file(n).entries
            if e.nominal is not None
        }
    )
    rng = np.random.default_rng(7)
    for i in range(0, w * h, 5):
        a[i // w, i % w] = nominals[int(rng.integers(0, len(nominals)))]
    imgs["inks37x23"] = (w, h, a)

    w, h = 24, 16
    y, x = np.mgrid[0:h, 0:w]
    a = np.zeros((h, w, 3), np.uint8)
    a[..., 0] = x * 10
    a[..., 1] = y * 16
    a[..., 2] = 200 - x * 8
    imgs["small24x16"] = (w, h, a)
    return imgs


def run(palettes, name, img, opts: DitherOptions) -> bytes:
    w, h, a = img
    out = dither_image(Image.frombytes("RGB", (w, h), a.tobytes()), palettes[name], opts)
    data = out.tobytes()
    assert len(data) == w * h
    return data


def opt_dict(o: dict) -> dict:
    """Full option set for cases.json, Python defaults filled in."""
    d = dict(mode="burkes", serpentine=True, exposure=1.0, saturation=1.0, shadows=0.0,
             highlights=0.0, tone=0.0, gamut=0.0, anchor=True, snap=True, dbs=None)
    d.update(o)
    return d


def to_opts(d: dict) -> DitherOptions:
    dbs = d["dbs"]
    return DitherOptions(
        mode=d["mode"], serpentine=d["serpentine"], exposure=d["exposure"], saturation=d["saturation"],
        shadows=d["shadows"], highlights=d["highlights"], tone=d["tone"], gamut=d["gamut"],
        anchor=d["anchor"], snap=d["snap"],
        dbs=None if dbs is None else DbsParams(**dbs),
    )


def gen_dither() -> int:
    if DITHER_OUT.exists():
        shutil.rmtree(DITHER_OUT / "images", ignore_errors=True)
        shutil.rmtree(DITHER_OUT / "palettes", ignore_errors=True)
    (DITHER_OUT / "images").mkdir(parents=True, exist_ok=True)
    (DITHER_OUT / "palettes").mkdir(parents=True, exist_ok=True)

    pal_src = files("opendisplay").joinpath("palettes")
    palettes = {}
    pal_info = {}
    for n in PALETTE_NAMES:
        shutil.copyfile(str(pal_src.joinpath(n)), DITHER_OUT / "palettes" / n)
        p = dp.load_palette_file(n)
        palettes[n] = p
        pal_info[n] = {
            "measured": p.measured,
            "preview_rgb": [list(c) for c in p.preview_rgb()],
            "inks": {e.name: i for i, e in enumerate(p.entries) if e.name},
        }

    imgs = make_images()
    img_info = {}
    for k, (w, h, a) in imgs.items():
        (DITHER_OUT / "images" / f"{k}.rgb").write_bytes(a.tobytes())
        img_info[k] = {"width": w, "height": h}

    cases = []
    blob = bytearray()

    def add(cid, category, img, pal, o):
        data = run(palettes, pal, imgs[img], to_opts(o))
        cases.append({
            "id": cid, "category": category, "image": img, "palette": pal, "options": o,
            "offset": len(blob), "length": len(data), "sha256": hashlib.sha256(data).hexdigest(),
        })
        blob.extend(data)

    # 1. Matrix: every mode x every palette x serpentine on/off x 4 images.
    for pal in PALETTE_NAMES:
        for mode in MODES:
            for ser in (True, False):
                for img in ("grad37x23", "ramps64x48", "noise33x17", "inks37x23"):
                    o = opt_dict({"mode": mode, "serpentine": ser})
                    add(f"matrix/{pal[:-5]}/{mode}/{'s' if ser else 'r'}/{img}", "matrix", img, pal, o)

    # 2. Pipeline options, one at a time and combined.
    variants = {
        "tone0.5": {"tone": 0.5}, "tone1": {"tone": 1.0},
        "gamut0.5": {"gamut": 0.5}, "gamut1": {"gamut": 1.0},
        "exp0.6": {"exposure": 0.6}, "exp1.7": {"exposure": 1.7},
        "sat0": {"saturation": 0.0}, "sat0.5": {"saturation": 0.5}, "sat1.8": {"saturation": 1.8},
        "shadows0.5": {"shadows": 0.5}, "highlights0.5": {"highlights": 0.5},
        "shadows1": {"shadows": 1.0}, "highlights1": {"highlights": 1.0},
        "all": {"exposure": 1.3, "saturation": 0.7, "shadows": 0.4, "highlights": 0.3, "tone": 0.6, "gamut": 0.8},
        "noanchor": {"anchor": False}, "nosnap": {"snap": False},
        "noanchor_nosnap": {"anchor": False, "snap": False},
    }
    vpals = ["ideal_bwr.json", "ideal_bwgbry.json", "spectra6_7in3_v2.json",
             "ideal_grayscale_16.json", "ep397yr_bwry.json"]
    for vname, v in variants.items():
        for pal in vpals:
            for mode in ("burkes", "ordered", "dizzy"):
                for img in ("ramps64x48", "noise33x17", "inks37x23"):
                    o = opt_dict({"mode": mode, **v})
                    add(f"opt/{vname}/{pal[:-5]}/{mode}/{img}", "options", img, pal, o)

    # 3. DBS (slow in Go to port; marked so the Go test can skip them).
    for pal in ("ideal_bwr.json", "spectra6_7in3_v2.json", "ideal_grayscale_4.json"):
        for dbs in ({"max_passes": 10}, {"max_passes": 3, "viewing_distance_cm": 25.0, "ppi": 200.0}):
            for img in ("small24x16", "inks37x23"):
                o = opt_dict({"dbs": dbs})
                add(f"dbs/{pal[:-5]}/{dbs['max_passes']}/{img}", "dbs", img, pal, o)

    (DITHER_OUT / "golden.bin").write_bytes(bytes(blob))
    (DITHER_OUT / "cases.json").write_text(json.dumps(
        {"epaper_dithering": "7.1.0", "images": img_info, "palettes": pal_info, "cases": cases},
        indent=0, separators=(",", ":")) + "\n")
    return len(cases)


def gen_palettes() -> int:
    PAL_OUT.mkdir(parents=True, exist_ok=True)
    by_obj = {id(dp.load_palette_file(n)): n for n in PALETTE_NAMES}
    # The 10 files ship as embedded data in Go; copy them here too.
    (PAL_OUT / "files").mkdir(exist_ok=True)
    for n in PALETTE_NAMES:
        shutil.copyfile(str(files("opendisplay").joinpath("palettes", n)), PAL_OUT / "files" / n)

    panels = [None, 0, 1, 8, 0x15, 0x16, 0x18, 0x1D, 0x1E, 0x28, 0x2F, 0x31, 0x3C, 0x43, 0x44, 0x46, 0x48, 0x4C, 35, 55, 66, 36, 54, 65, 0xFFFF]
    lookups = []
    for pic in panels:
        for scheme in range(0, 10):  # 9 is invalid
            for measured in (True, False):
                rec = {"panel": pic, "scheme": scheme, "use_measured": measured}
                try:
                    rec["file"] = by_obj[id(dp.get_palette_for_display(pic, scheme, measured))]
                except ValueError:
                    rec["error"] = True
                lookups.append(rec)
    doc = {
        "panels_4gray": sorted(dp.PANELS_4GRAY),
        "gray4_codes": [{"panel": p, "codes": list(dp.get_gray4_codes(p))} for p in panels],
        "bwry_codes": [{"panel": p, "codes": list(_BWRY_IDENTITY)} for p in panels],
        "lookups": lookups,
        "ideal_files": {str(int(k)): v for k, v in dp.IDEAL_PALETTE_FILES.items()},
        "measured_files": [{"panel": k[0], "scheme": int(k[1]), "file": v} for k, v in dp.MEASURED_PALETTE_FILES.items()],
    }
    (PAL_OUT / "golden.json").write_text(json.dumps(doc, indent=1) + "\n")
    return len(lookups)


if __name__ == "__main__":
    n = gen_dither()
    m = gen_palettes()
    print(f"dither cases: {n}, palette lookups: {m}")

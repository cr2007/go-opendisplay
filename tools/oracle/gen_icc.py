"""Generate LittleCMS goldens for the Go icc package (icc/testdata).

Run from this directory:
  uv run gen_icc.py

The profiles are built in Go. Write them first:
  WRITE_ICC=1 go test ./icc -run TestProfileFiles

Files under icc/testdata/:
  <name>.icc          test profile (input, written by Go)
  lattice.png         the pixels to convert: a 33x33x33 colour cube and four
                      256-step ramps (gray, red, green, blue), in one row
  <name>.default.png  ImageCms.profileToProfile to the built-in sRGB profile,
                      default flags and intent. py-opendisplay does the same
  <name>.noopt.png    the same with Flags.NOOPTIMIZE (lcms float pipeline)

The script also checks that py-opendisplay normalize_source_image gives the
default output.
"""

from __future__ import annotations

import io
from pathlib import Path

import numpy as np
import PIL
from PIL import Image, ImageCms, features

from opendisplay.encoding import normalize_source_image

OUT = Path(__file__).resolve().parents[2] / "icc" / "testdata"


def lattice() -> np.ndarray:
    n = 33
    levels = np.round(np.arange(n) * 255 / (n - 1)).astype(np.uint8)
    cube = np.stack(np.meshgrid(levels, levels, levels, indexing="ij"), -1).reshape(-1, 3)
    ramp = np.arange(256, dtype=np.uint8)
    zero = np.zeros(256, np.uint8)
    ramps = [np.stack(c, -1) for c in ((ramp, ramp, ramp), (ramp, zero, zero), (zero, ramp, zero), (zero, zero, ramp))]
    return np.concatenate([cube, *ramps]).reshape(1, -1, 3)


def to_srgb(px: np.ndarray, profile: bytes, flags: ImageCms.Flags) -> np.ndarray:
    src = ImageCms.ImageCmsProfile(io.BytesIO(profile))
    out = ImageCms.profileToProfile(
        Image.fromarray(px, "RGB"), src, ImageCms.createProfile("sRGB"), outputMode="RGB", flags=flags
    )
    return np.asarray(out)


def save(name: str, px: np.ndarray) -> None:
    Image.fromarray(px, "RGB").save(OUT / name, optimize=True)


def main() -> None:
    profiles = sorted(OUT.glob("*.icc"))
    if not profiles:
        raise SystemExit("no icc/testdata/*.icc: run WRITE_ICC=1 go test ./icc -run TestProfileFiles")
    px = lattice()
    save("lattice.png", px)
    print(f"Pillow {PIL.__version__}, lcms {features.version('littlecms2')}, {px.shape[1]} pixels")
    for path in profiles:
        profile = path.read_bytes()
        default = to_srgb(px, profile, ImageCms.Flags.NONE)
        noopt = to_srgb(px, profile, ImageCms.Flags.NOOPTIMIZE)
        img = Image.fromarray(px, "RGB")
        img.info["icc_profile"] = profile
        if not np.array_equal(np.asarray(normalize_source_image(img)), default):
            raise SystemExit(f"{path.stem}: py-opendisplay normalize_source_image differs from the default output")
        save(f"{path.stem}.default.png", default)
        save(f"{path.stem}.noopt.png", noopt)
        diff = np.abs(default.astype(int) - noopt.astype(int)).max(-1)
        print(f"{path.stem:10s} default vs NOOPTIMIZE: {np.count_nonzero(diff)} pixels differ, max {diff.max()}")


if __name__ == "__main__":
    main()

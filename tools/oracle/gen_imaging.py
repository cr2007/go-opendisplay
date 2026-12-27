"""Generate golden files for the Go imaging package (imaging/testdata).

Run from this directory:
  uv run gen_imaging.py            write all goldens, then check Go zlib output
  uv run gen_imaging.py --verify   only check Go zlib output

Files under imaging/testdata/:
  src/<name>.png        deterministic source images (RGB, RGBA, L)
  norm/<name>.png       normalize_source_image(src), as RGB
  fit/<case>.png        normalize -> _rotate_source_image -> fit_image, as RGB
  cases.json            fit cases, encoder cases, partial cases, zlib cases
  zlib/<name>.bin       raw encoder output to compress
  zlib/<name>.go.z      Go Compress output; written by
                        `go test ./imaging -run TestCompress -update`

The --verify step decompresses every .go.z with Python zlib (wbits 9) and
compares it with the .bin file.
"""

from __future__ import annotations

import base64
import json
import sys
import zlib
from pathlib import Path

import numpy as np
from PIL import Image

from opendisplay.device.imaging import _rotate_source_image, prepare_image
from opendisplay.encoding import (
    encode_1bpp,
    encode_2bpp,
    encode_4bpp,
    encode_bitplanes,
    encode_gray4_bitplanes,
    encode_image,
    fit_image,
    normalize_source_image,
)
from opendisplay.encoding.multipass import encode_multipass
from opendisplay.exceptions import FrameLayoutError
from opendisplay.models.capabilities import DeviceCapabilities
from opendisplay.models.enums import ColorScheme, FitMode, Rotation
from opendisplay.models.panel_drive import CalibrationEntry, DisplayCalibration
from opendisplay.encoding.layout import IDENTITY, SPLIT_LAYOUT
from opendisplay.partial import PartialState, align_rect, compute_bounding_rect, encode_segment_wire

OUT = Path(__file__).resolve().parents[2] / "imaging" / "testdata"
RNG = np.random.default_rng(20261122)


def b64(data: bytes) -> str:
    return base64.b64encode(data).decode()


def smooth(w: int, h: int, bands: int) -> np.ndarray:
    """Gradients, a hard edge and noise: exercises ringing and clipping."""
    y, x = np.mgrid[0:h, 0:w]
    chans = []
    for c in range(bands):
        v = 127 + 120 * np.sin((x * (c + 1) / max(w, 1) + y / max(h, 1)) * 3.1)
        v = np.where((x > w // 3) & (y < h // 2), 255 - v, v)
        v = v + RNG.normal(0, 18, size=v.shape)
        chans.append(np.clip(v, 0, 255))
    return np.stack(chans, axis=-1).astype(np.uint8)


def sources() -> dict[str, Image.Image]:
    rgba = smooth(29, 45, 4)
    alpha = np.tile(np.linspace(0, 255, 29).astype(np.uint8), (45, 1))
    alpha[:5] = 0
    alpha[-5:] = 255
    rgba[..., 3] = alpha
    return {
        "rgb61x37": Image.fromarray(smooth(61, 37, 3), "RGB"),
        "rgba29x45": Image.fromarray(rgba, "RGBA"),
        "rgb7x5": Image.fromarray(RNG.integers(0, 256, (5, 7, 3), dtype=np.uint8), "RGB"),
        "gray40x40": Image.fromarray(smooth(40, 40, 1)[..., 0], "L"),
        "rgb160x120": Image.fromarray(smooth(160, 120, 3), "RGB"),
    }


TARGETS = [(32, 20), (20, 32), (100, 60), (13, 9), (37, 61)]


def gen_fit(cases: dict) -> None:
    for d in ("src", "norm", "fit"):
        (OUT / d).mkdir(parents=True, exist_ok=True)
    fit_cases = []
    for name, img in sources().items():
        img.save(OUT / "src" / f"{name}.png")
        norm = normalize_source_image(img)
        norm.convert("RGB").save(OUT / "norm" / f"{name}.png")
        for rot in Rotation:
            rotated = _rotate_source_image(norm, rot)
            for mode in FitMode:
                for w, h in TARGETS:
                    case = f"{name}_r{rot.value}_{mode.name.lower()}_{w}x{h}"
                    out = fit_image(rotated, (w, h), mode).convert("RGB")
                    assert out.size == (w, h)
                    out.save(OUT / "fit" / f"{case}.png")
                    fit_cases.append(
                        {"name": case, "src": name, "rotation": rot.value, "fit": int(mode), "w": w, "h": h}
                    )
    cases["fit"] = fit_cases


def pal(idx: np.ndarray) -> Image.Image:
    return Image.fromarray(idx.astype(np.uint8), mode="P")


SIZES = [(13, 7), (16, 4), (33, 5), (1, 1), (8, 3), (7, 2)]


def gen_encoders(cases: dict) -> None:
    enc = []

    def add(func: str, idx: np.ndarray, out: bytes | tuple[bytes, bytes], **params) -> None:
        h, w = idx.shape
        if isinstance(out, tuple):
            out = out[0] + out[1]
        enc.append({"func": func, "w": w, "h": h, "indices": b64(idx.astype(np.uint8).tobytes()), "out": b64(out), **params})

    for w, h in SIZES:
        def ri(n: int) -> np.ndarray:
            return RNG.integers(0, n, (h, w))

        add("1bpp", (i := ri(3)), encode_1bpp(pal(i)))
        add("2bpp", (i := ri(8)), encode_2bpp(pal(i)))
        add("2bpp", (i := ri(4)), encode_2bpp(pal(i), codes=(0, 1, 3, 2)), codes=[0, 1, 3, 2])
        for bw in (False, True):
            for half in (False, True):
                i = ri(16) if not bw else ri(7)
                if half and (w // 2 == 0 or w // 2 % 2):
                    continue  # refused: a half does not end on a byte
                add("4bpp", i, encode_4bpp(pal(i), bwgbry_mapping=bw, layout=SPLIT_LAYOUT if half else IDENTITY), bwgbry=bw, half=half)
        for scheme in (ColorScheme.BWR, ColorScheme.BWY):
            add("bitplanes", (i := ri(3)), encode_bitplanes(pal(i), scheme), scheme=int(scheme))
        for codes in ((0, 2, 1, 3), (3, 2, 1, 0)):
            add("gray4", (i := ri(4)), encode_gray4_bitplanes(pal(i), codes), codes=list(codes))
        for scheme in (ColorScheme.MONO, ColorScheme.BWRY, ColorScheme.BWGBRY, ColorScheme.GRAYSCALE_16,
                       ColorScheme.SEVEN_COLOR, ColorScheme.BWGBRY_SPLIT):
            i = ri(6)
            try:
                add("image", i, encode_image(pal(i), scheme), scheme=int(scheme))
            except FrameLayoutError as err:
                add("image", i, b"", scheme=int(scheme), error=str(err))
        entry_codes = [int(c) for c in RNG.integers(0, 1 << 16, 5)]
        entries = tuple(CalibrationEntry(codes=c, lab_l=0, lab_a=0, lab_b=0) for c in entry_codes)
        calib = DisplayCalibration(instance_number=0, mode_index=0, flags=0, entries=entries)
        for passes in (1, 3, 8):
            add("multipass", (i := ri(5)), encode_multipass(i.astype(np.uint8), calib, passes),
                entry_codes=entry_codes, passes=passes)
    cases["encoders"] = enc


def gen_partial(cases: dict) -> None:
    part = []
    w, h = 37, 11
    idx = RNG.integers(0, 6, (h, w)).astype(np.uint8)
    img = pal(idx)
    for scheme in (0, 3, 4, 5, 6, 7, 8):
        for x, y, rw, rh in ((0, 0, 37, 11), (8, 2, 16, 5), (3, 1, 5, 3)):
            part.append({"kind": "segment", "w": w, "h": h, "indices": b64(idx.tobytes()), "scheme": scheme,
                         "rect": [x, y, rw, rh], "out": b64(encode_segment_wire(img, x, y, rw, rh, ColorScheme(scheme)))})
    old = idx.tobytes()
    for change in ([], [(0, 0)], [(36, 10)], [(5, 3), (20, 7)]):
        new = bytearray(old)
        for cx, cy in change:
            new[cy * w + cx] ^= 1
        bbox = compute_bounding_rect(old, bytes(new), w, h)
        aligned = align_rect(*bbox, w, h, pixels_per_byte=8) if bbox else None
        part.append({"kind": "bbox", "w": w, "h": h, "old": b64(old), "new": b64(bytes(new)),
                     "bbox": list(bbox) if bbox else None, "aligned": list(aligned) if aligned else None})
    st = PartialState()
    st.commit(0xDEADBEEF, old, w, h)
    part.append({"kind": "state", "out": b64(st.to_bytes())})
    part.append({"kind": "state", "out": b64(PartialState().to_bytes())})
    cases["partial"] = part


def gen_zlib(cases: dict) -> None:
    (OUT / "zlib").mkdir(parents=True, exist_ok=True)
    photo = Image.fromarray(smooth(400, 300, 3), "RGB")
    raws = {
        "empty": b"",
        "short": b"abc",
        "zeros": bytes(5000),
        "random": RNG.integers(0, 256, 4000, dtype=np.uint8).tobytes(),
    }
    for scheme in (ColorScheme.MONO, ColorScheme.BWRY, ColorScheme.BWGBRY, ColorScheme.GRAYSCALE_4):
        caps = DeviceCapabilities(width=400, height=300, color_scheme=scheme)
        data, _, _ = prepare_image(photo, capabilities=caps, compress=False)
        raws[f"frame_{scheme.name.lower()}"] = data
    zc = []
    for name, raw in raws.items():
        (OUT / "zlib" / f"{name}.bin").write_bytes(raw)
        co = zlib.compressobj(level=6, method=zlib.DEFLATED, wbits=9)
        zc.append({"name": name, "size": len(raw), "python_size": len(co.compress(raw) + co.flush())})
    cases["zlib"] = zc


def verify_zlib() -> None:
    files = sorted((OUT / "zlib").glob("*.go.z"))
    if not files:
        print("no Go zlib output yet; run: go test ./imaging -run TestCompress -update")
        return
    for f in files:
        raw = (OUT / "zlib" / f.name.replace(".go.z", ".bin")).read_bytes()
        data = f.read_bytes()
        assert (data[0] >> 4) + 8 == 9, f"{f.name}: header window is not 9 bits"
        assert zlib.decompress(data, 9) == raw, f"{f.name}: Python zlib output differs"
    print(f"verified {len(files)} Go zlib streams with Python zlib")


def main() -> None:
    if "--verify" not in sys.argv:
        cases: dict = {}
        gen_fit(cases)
        gen_encoders(cases)
        gen_partial(cases)
        gen_zlib(cases)
        (OUT / "cases.json").write_text(json.dumps(cases, indent=1) + "\n")
        print(f"wrote {len(cases['fit'])} fit, {len(cases['encoders'])} encoder, "
              f"{len(cases['partial'])} partial, {len(cases['zlib'])} zlib cases")
    verify_zlib()


if __name__ == "__main__":
    main()

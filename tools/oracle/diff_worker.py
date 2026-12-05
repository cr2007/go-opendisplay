"""Differential test worker: py-opendisplay answers the Go oracle tests.

Run from the repo root:
  uv run --frozen --project tools/oracle python tools/oracle/diff_worker.py

Reads one JSON request per line on stdin and writes one JSON reply per line
on stdout. Byte fields are base64. A request is {"op": name, ...}. A reply
that fails in Python is {"error": text}. The Go side is the files
*oracle_diff_test.go (build tag oracle).

inflate9 inflates one byte per call. zlib then reads a back-reference only
from its 512-byte window, as the firmware does. In one call with a large
output buffer, zlib also reads from that buffer and accepts any distance.
"""

from __future__ import annotations

import base64
import json
import logging
import sys
import zlib
from pathlib import Path

import numpy as np
from epaper_dithering import DitherMode
from PIL import Image

sys.path.insert(0, str(Path(__file__).resolve().parent))
from gen_advert import advert_case  # noqa: E402

from opendisplay.device.imaging import prepare_image  # noqa: E402
from opendisplay.models.buzzer_activate import BuzzerActivateConfig, note_to_index  # noqa: E402
from opendisplay.models.capabilities import DeviceCapabilities  # noqa: E402
from opendisplay.models.enums import ColorScheme, FitMode, Rotation  # noqa: E402
from opendisplay.models.led_flash import LedFlashConfig, LedFlashStep  # noqa: E402
from opendisplay.protocol import commands as c  # noqa: E402
from opendisplay.protocol import responses as r  # noqa: E402
from opendisplay.protocol.config_parser import parse_config_response  # noqa: E402
from opendisplay.protocol.config_serializer import serialize_config  # noqa: E402

logging.disable(logging.WARNING)


def unb64(s: str | None) -> bytes:
    return base64.b64decode(s or "")


def b64(b: bytes) -> str:
    return base64.b64encode(b).decode()


def inflate9(q: dict) -> dict:
    d = zlib.decompressobj(wbits=9)
    out, buf = bytearray(), unb64(q["data"])
    while not d.eof:
        chunk = d.decompress(buf, 1)
        if not chunk and d.unconsumed_tail == buf:
            break
        out += chunk
        buf = d.unconsumed_tail
    if not d.eof or d.unused_data:
        return {"error": f"eof {d.eof}, {len(d.unused_data)} unused bytes"}
    return {"out": b64(out)}


def prepare(q: dict) -> dict:
    mode = q["mode"]
    img = Image.frombytes(mode, (q["w"], q["h"]), unb64(q["pixels"]))
    codes = tuple(q["bwry_codes"]) if q.get("bwry_codes") else None
    caps = DeviceCapabilities(width=q["pw"], height=q["ph"], color_scheme=ColorScheme(q["scheme"]),
                              rotation=q["caps_rotation"], bwry_codes=codes)
    data, _, idx = prepare_image(
        img, capabilities=caps, use_measured_palettes=not q["ideal"], panel_ic_type=q.get("panel_ic"),
        dither_mode=DitherMode(q["dither"]), compress=False, exposure=q["exposure"],
        saturation=q["saturation"], shadows=q["shadows"], highlights=q["highlights"], tone=q["tone"],
        gamut=q["gamut"], fit=FitMode(q["fit"]), rotate=Rotation(q["rotate"]),
    )
    return {"data": b64(data), "idx": b64(np.asarray(idx).astype(np.uint8).tobytes())}


def advert(q: dict) -> dict:
    return advert_case(unb64(q["data"]))


def led_build(q: dict) -> dict:
    s = q["steps"]
    cfg = LedFlashConfig(mode=q["mode"], brightness=q["brightness"], step1=LedFlashStep(*s[0]),
                         step2=LedFlashStep(*s[1]), step3=LedFlashStep(*s[2]),
                         group_repeats=q.get("group_repeats"), reserved=q["reserved"])
    return {"out": b64(cfg.to_bytes())}


def led_parse(q: dict) -> dict:
    cfg = LedFlashConfig.from_bytes(unb64(q["data"]))
    return {"mode": cfg.mode, "brightness": cfg.brightness, "group_repeats": cfg.group_repeats,
            "reserved": cfg.reserved,
            "steps": [[st.color, st.flash_count, st.loop_delay_units, st.inter_delay_units]
                      for st in (cfg.step1, cfg.step2, cfg.step3)]}


def melody(q: dict) -> dict:
    return {"out": b64(BuzzerActivateConfig.melody(q["notes"], **q["opts"]).to_bytes())}


def note(q: dict) -> dict:
    return {"index": note_to_index(q["name"])}


def single_tone(q: dict) -> dict:
    cfg = BuzzerActivateConfig.single_tone(frequency_hz=q["hz"], duration_ms=q["ms"], repeats=q["repeats"])
    return {"out": b64(cfg.to_bytes())}


def frame(q: dict) -> dict:
    a, data, name = q["args"], unb64(q.get("data")), q["name"]
    parts: list[bytes]
    if name == "deep_sleep":
        parts = [c.build_deep_sleep_command(a[0] or None)]
    elif name == "config_write":
        first, rest = c.build_write_config_command(data)
        parts = [first, *rest]
    elif name == "dw_start_compressed":
        parts = list(c.build_direct_write_start_compressed(a[0], data, a[1]))
    elif name == "dw_end":
        parts = [c.build_direct_write_end_command(a[0]) if a[1] < 0 else c.build_direct_write_end_with_etag(*a)]
    elif name == "pipe_end":
        parts = [c.build_pipe_write_end_command(a[0], None if a[1] < 0 else a[1])]
    elif name == "partial_start":
        parts = list(c.build_direct_write_partial_start(*a[:7], data, a[7]))
    elif name == "pipe_start":
        part = c.PipePartialRequest(*a[5:10]) if len(a) > 5 else None
        parts = [c.build_pipe_write_start_command(bool(a[0]), a[1], a[2], a[3], a[4], partial=part)]
    elif name == "pipe_data":
        parts = [c.build_pipe_write_data_command(a[0], data)]
    else:
        raise KeyError(name)
    return {"parts": [b64(p) for p in parts]}


def acks(q: dict) -> dict:
    return {"acked": sorted(r.unpack_ack_ranges(q["hs"], q["mask"], q["base"]))}


def config(q: dict) -> dict:
    cfg = parse_config_response(unb64(q["data"]), require_display=q["require_display"])
    return {"out": b64(serialize_config(cfg))}


OPS = {f.__name__: f for f in (inflate9, prepare, advert, led_build, led_parse, melody, note, single_tone,
                               frame, acks, config)}


def main() -> None:
    for line in sys.stdin:
        q = json.loads(line)
        try:
            out = OPS[q["op"]](q)
        except Exception as err:  # noqa: BLE001
            out = {"error": f"{type(err).__name__}: {err}"}
        sys.stdout.write(json.dumps(out) + "\n")
        sys.stdout.flush()


if __name__ == "__main__":
    main()

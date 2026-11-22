"""Python side of the Go vs Python benchmark (py-opendisplay pinned in tools/oracle).

Run from tools/oracle:
  uv run ../bench/bench_py.py prepare [--case NAME|all] [-n 15] [--warmup 2]
  uv run ../bench/bench_py.py pyperf [pyperf options] -o ../../bench-results/py_pyperf.json
  uv run ../bench/bench_py.py device [--image PATH] [--run N]

Every command writes JSON lines to stdout and progress to stderr.
The device command reads OPENDISPLAY_DEVICE and the key file of that device.
It never prints the key, the address or the config.
"""

from __future__ import annotations

import argparse
import asyncio
import gc
import hashlib
import json
import logging
import os
import re
import sys
import time
from dataclasses import dataclass
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
PHOTO = REPO / "testdata" / "bench" / "photo.png"

logging.disable(logging.WARNING)  # firmware warnings are expected noise

now = time.perf_counter_ns


def ms(ns: int) -> float:
    return round(ns / 1e6, 3)


# --------------------------------------------------------------------------- prepare


@dataclass(frozen=True)
class Case:
    name: str
    w: int
    h: int
    scheme: str
    panel: int | None
    dither: str
    tone: float = 0.0
    gamut: float = 0.0
    dbs: bool = False


CASES = [
    Case("mono_800x480_burkes", 800, 480, "MONO", 0x3B, "burkes"),
    Case("mono_800x480_floyd_steinberg", 800, 480, "MONO", 0x3B, "floyd_steinberg"),
    Case("mono_800x480_atkinson", 800, 480, "MONO", 0x3B, "atkinson"),
    Case("mono_800x480_ordered", 800, 480, "MONO", 0x3B, "ordered"),
    Case("mono_800x480_none", 800, 480, "MONO", 0x3B, "none"),
    Case("bwr_400x300_burkes", 400, 300, "BWR", None, "burkes"),
    Case("bwry_400x300_burkes", 400, 300, "BWRY", None, "burkes"),
    Case("gray4_800x480_burkes", 800, 480, "GRAYSCALE_4", 0x0008, "burkes"),
    Case("bwgbry_800x480_burkes", 800, 480, "BWGBRY", None, "burkes"),
    Case("bwgbry_800x480_fs_tone_gamut", 800, 480, "BWGBRY", None, "floyd_steinberg", 1.0, 1.0),
    Case("seven_color_600x448_burkes", 600, 448, "SEVEN_COLOR", None, "burkes"),
    Case("mono_400x300_dbs", 400, 300, "MONO", 0x3B, "burkes", dbs=True),
]
BY_NAME = {c.name: c for c in CASES}
PYPERF_CASES = ["mono_800x480_burkes", "bwgbry_800x480_burkes", "mono_400x300_dbs"]


def load_photo():
    from PIL import Image

    img = Image.open(PHOTO)
    img.load()  # decode once: the timed call must not include PNG decode
    return img


def prepare_fn(case: Case, img):
    """Return a zero-argument callable that runs prepare_image once and returns the image bytes."""
    from epaper_dithering import DbsParams, DitherMode
    from opendisplay.device.imaging import prepare_image
    from opendisplay.models.capabilities import DeviceCapabilities
    from opendisplay.models.enums import ColorScheme, FitMode

    caps = DeviceCapabilities(width=case.w, height=case.h, color_scheme=ColorScheme[case.scheme], rotation=0)
    mode = DitherMode(case.dither)
    dbs = DbsParams() if case.dbs else None

    def run() -> bytes:
        data, _, _ = prepare_image(
            img,
            capabilities=caps,
            use_measured_palettes=True,
            panel_ic_type=case.panel,
            dither_mode=mode,
            compress=False,
            tone=case.tone,
            gamut=case.gamut,
            fit=FitMode.COVER,
            dbs=dbs,
        )
        return data

    return run


def cmd_prepare(args: argparse.Namespace) -> None:
    names = [c.name for c in CASES] if args.case == "all" else [args.case]
    for n in names:
        if n not in BY_NAME:
            sys.exit(f"unknown case {n}; known: {', '.join(BY_NAME)}")
    img = load_photo()
    for name in names:
        case = BY_NAME[name]
        n, warmup = (3, 1) if case.dbs else (args.n, args.warmup)
        run = prepare_fn(case, img)
        data = b""
        for _ in range(warmup):
            data = run()
        times = []
        for _ in range(n):
            gc.collect()
            t0 = now()
            data = run()
            times.append(ms(now() - t0))
        print(
            json.dumps(
                {
                    "impl": "python",
                    "kind": "prepare",
                    "case": name,
                    "n": n,
                    "warmup": warmup,
                    "ms": times,
                    "data_bytes": len(data),
                    "data_sha256": hashlib.sha256(data).hexdigest(),
                }
            ),
            flush=True,
        )
        print(f"{name}: median {sorted(times)[len(times) // 2]} ms", file=sys.stderr)


# --------------------------------------------------------------------------- pyperf


def cmd_pyperf(argv: list[str]) -> None:
    import pyperf

    img = load_photo()
    # pyperf refuses to replace an output file, and it appends later benchmarks to the file itself.
    out = next((a.split("=", 1)[1] if a.startswith("--output=") else argv[i + 1]
                for i, a in enumerate(argv) if a in ("-o", "--output") or a.startswith("--output=")), None)
    if out and "--worker" not in argv:
        Path(out).unlink(missing_ok=True)
    # Workers re-run this script, so keep the subcommand in their argv.
    runner = pyperf.Runner(program_args=(sys.argv[0], "pyperf"))
    for name in PYPERF_CASES:
        runner.bench_func(name, prepare_fn(BY_NAME[name], img))
    if out and not runner.args.worker:  # pyperf stores the interpreter path and the host name: drop both
        import socket

        f = Path(out)
        f.write_text(f.read_text().replace(str(Path.home()), "~").replace(socket.gethostname(), "host"))


# --------------------------------------------------------------------------- device


def read_key(mac: str) -> bytes:
    path = Path.home() / ".config" / "go-opendisplay" / "keys" / f"{mac.replace(':', '').upper()}.key"
    return bytes.fromhex("".join(path.read_text().split()))


def scrub(text: str, mac: str) -> str:
    plain = mac.replace(":", "")
    text = re.sub(re.escape(mac), "<dev>", text, flags=re.I)
    return re.sub(re.escape(plain), "<dev>", text, flags=re.I)


def hist(ops) -> dict[str, int]:
    out: dict[str, int] = {}
    for op in ops:
        out[f"{op:04x}"] = out.get(f"{op:04x}", 0) + 1
    return out


class Probe:
    """Counts and timestamps transport writes and notifications. Patches methods; never changes them."""

    UPLOAD_OPS = (0x0080, 0x0070)

    def __init__(self) -> None:
        self.t: dict[str, int] = {}
        self.writes: list[tuple[int, int, int, int]] = []  # (t_start, t_end, opcode, size)
        self.notifies: list[tuple[int, int, int]] = []  # (t, opcode, size)
        self.prep: tuple[int, int] | None = None
        self.comp_ns = 0
        self.data = b""
        self.compressed_len: int | None = None

    def mark(self, key: str) -> None:
        self.t.setdefault(key, now())

    def stage(self, owner, name: str, start: str, end: str) -> None:
        """Wrap async method `name` of `owner`; record time of first entry and last exit."""
        orig = getattr(owner, name)
        probe = self

        async def wrapper(*a, **k):
            probe.t.setdefault(start, now())
            try:
                return await orig(*a, **k)
            finally:
                probe.t[end] = now()

        setattr(owner, name, wrapper)

    def install(self) -> None:
        from opendisplay.device import api, facade
        from opendisplay.device.security import SecurityView
        from opendisplay.transport import connection as conn

        probe = self

        # scan: BleakScanner is only used for find_device_by_address on the MAC path.
        real_scanner = conn.BleakScanner

        class ScanShim:
            @staticmethod
            async def find_device_by_address(*a, **k):
                probe.t.setdefault("scan_start", now())
                try:
                    return await real_scanner.find_device_by_address(*a, **k)
                finally:
                    probe.t.setdefault("scan_end", now())

        conn.BleakScanner = ScanShim

        self.stage(conn.BLEConnection, "connect", "conn_start", "conn_end")
        self.stage(conn.BLEConnection, "disconnect", "disc_start", "disc_end")
        self.stage(api.Device, "_first_read", "fw_start", "fw_end")
        self.stage(SecurityView, "establish", "auth_start", "auth_end")

        orig_read = api._read_config

        async def read_config(legacy):
            probe.t.setdefault("cfg_start", now())
            try:
                return await orig_read(legacy)
            finally:
                probe.t["cfg_end"] = now()

        api._read_config = read_config

        from opendisplay.device import imaging

        orig_comp = imaging.compress_image_data

        def compress_image_data(*a, **k):
            t0 = now()
            try:
                return orig_comp(*a, **k)
            finally:
                probe.comp_ns += now() - t0

        imaging.compress_image_data = compress_image_data

        orig_prep = facade.OpenDisplayDevice._prepare_image

        def prepare_image(dev, *a, **k):
            t0 = now()
            try:
                out = orig_prep(dev, *a, **k)
            finally:
                probe.prep = (t0, now())
            probe.data = out[0]
            probe.compressed_len = None if out[1] is None else len(out[1])
            return out

        facade.OpenDisplayDevice._prepare_image = prepare_image

        orig_write = conn.BLEConnection.write_command

        async def write_command(self, data, *a, **k):
            t0 = now()
            try:
                return await orig_write(self, data, *a, **k)
            finally:
                op = int.from_bytes(bytes(data[:2]).ljust(2, b"\0"), "big")
                probe.writes.append((t0, now(), op, len(data)))

        conn.BLEConnection.write_command = write_command

        orig_cb = conn.BLEConnection._notification_callback

        def notification_callback(self, sender, data):
            t = now()
            op = int.from_bytes(bytes(data[:2]).ljust(2, b"\0"), "big")
            probe.notifies.append((t, op, len(data)))
            return orig_cb(self, sender, data)

        conn.BLEConnection._notification_callback = notification_callback

    def report(self, run: int, image: Path) -> dict:
        t = self.t
        t0 = t["scan_start"]

        def off(x: int) -> float:
            return ms(x - t0)

        # Same windows as the Go harness: the upload is every write from the first upload START on,
        # and every notification between that write and the end of upload_image().
        up = [w for w in self.writes if w[2] in self.UPLOAD_OPS]
        first_up = up[0]
        sent = [w for w in self.writes if w[0] >= first_up[0]]
        last_w = max(sent, key=lambda w: w[1])
        got = [n for n in self.notifies if first_up[0] <= n[0] <= t["upload_end"]]
        refreshed = next(n for n in got if n[1] == 0x0073 and n[0] >= first_up[0])
        path = "direct" if [w for w in sent if w[2] in self.UPLOAD_OPS][-1][2] == 0x0070 else "pipe"  # last START wins
        comp = self.comp_ns
        stages = {
            "scan": ms(t["scan_end"] - t["scan_start"]),
            "connect": ms(t["conn_end"] - t["scan_end"]),
            "auth": ms(t["auth_end"] - t["auth_start"]),
            "fw_version": ms(t["fw_end"] - t["fw_start"]),
            "config_read": ms(t["cfg_end"] - t["cfg_start"]),
            "prepare": ms(self.prep[1] - self.prep[0] - comp),
            "compress": ms(comp),
            "transfer": ms(last_w[1] - first_up[0]),
            "refresh_wait": ms(refreshed[0] - last_w[1]),
            "disconnect": ms(t["disc_end"] - t["disc_start"]),
            "total": ms(t["disc_end"] - t["scan_start"]),
            "link_on": ms(t["disc_end"] - t["scan_end"]),
        }
        # Command order before the first upload write: W = client write, N = notification.
        events = [(w[0], "W", w[2], w[3]) for w in self.writes] + [(n[0], "N", n[1], n[2]) for n in self.notifies]
        events.sort()
        seq = [f"{d} {op:04x} {size}" for ts, d, op, size in events if ts < first_up[0]]
        return {
            "impl": "python",
            "kind": "device",
            "run": run,
            "image": image.name,
            **stages,
            "writes": len(sent),
            "write_bytes": sum(w[3] for w in sent),
            "notifies": len(got),
            "notify_bytes": sum(n[2] for n in got),
            "data_bytes": len(self.data),
            "compressed_bytes": self.compressed_len or 0,
            "data_sha256": hashlib.sha256(self.data).hexdigest(),
            "path": path,
            "first_upload_opcode": f"{first_up[2]:04x}",
            "session_writes": len(self.writes),
            "session_write_bytes": sum(w[3] for w in self.writes),
            "session_notifies": len(self.notifies),
            "session_notify_bytes": sum(n[2] for n in self.notifies),
            "t_ms": {k: off(v) for k, v in sorted(t.items(), key=lambda kv: kv[1])},
            "connect_seq": seq,
            "ops_w": hist(w[2] for w in self.writes),
            "ops_n": hist(n[1] for n in self.notifies),
        }


async def device_once(image_path: Path, run: int) -> dict:
    from PIL import Image
    from epaper_dithering import DitherMode

    import opendisplay
    from opendisplay.models.enums import FitMode, RefreshMode, Rotation
    from opendisplay.sec2.keystore import DEFAULT_PATH, JsonFileKeyStore

    mac = os.environ["OPENDISPLAY_DEVICE"]
    key = read_key(mac)
    image = Image.open(image_path)  # lazy open, as the CLI does
    t = now()
    image.load()  # decode before the timed stages; reported on its own
    decode = ms(now() - t)

    probe = Probe()
    probe.install()
    dev = opendisplay.connect(address=mac, encryption_key=key, timeout=10.0, key_store=JsonFileKeyStore(DEFAULT_PATH))
    try:
        await dev.__aenter__()
        try:
            await dev.legacy.upload_image(
                image,
                refresh_mode=RefreshMode.FULL,
                dither_mode=DitherMode.BURKES,
                compress=True,
                serpentine=True,
                exposure=1.0,
                saturation=1.0,
                shadows=0.0,
                highlights=0.0,
                tone=0.0,
                gamut=0.0,
                fit=FitMode.COVER,
                rotate=Rotation.ROTATE_0,
            )
            probe.t["upload_end"] = now()
        finally:
            await dev.__aexit__(None, None, None)
        out = probe.report(run, image_path)
    except BaseException as exc:
        raise RuntimeError(f"{type(exc).__name__}: {scrub(str(exc), mac)}") from None
    out["decode"] = decode
    return out


def cmd_device(args: argparse.Namespace) -> None:
    if "OPENDISPLAY_DEVICE" not in os.environ:
        sys.exit("set OPENDISPLAY_DEVICE")
    try:
        out = asyncio.run(device_once(Path(args.image), args.run))
    except RuntimeError as exc:
        print(json.dumps({"impl": "python", "kind": "device", "run": args.run, "error": str(exc)}), flush=True)
        sys.exit(1)
    print(json.dumps(out), flush=True)


# --------------------------------------------------------------------------- main


def main() -> None:
    if len(sys.argv) > 1 and sys.argv[1] == "pyperf":
        del sys.argv[1]  # the rest belongs to pyperf's own parser
        cmd_pyperf(sys.argv[1:])
        return
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = ap.add_subparsers(dest="cmd", required=True)
    p = sub.add_parser("prepare")
    p.add_argument("--case", default="all")
    p.add_argument("-n", type=int, default=15)
    p.add_argument("--warmup", type=int, default=2)
    p.set_defaults(fn=cmd_prepare)
    d = sub.add_parser("device")
    d.add_argument("--image", default=str(PHOTO))
    d.add_argument("--run", type=int, default=1)
    d.set_defaults(fn=cmd_device)
    sub.add_parser("pyperf", help="pyperf run of three cases; takes pyperf options")
    args = ap.parse_args()
    args.fn(args)


if __name__ == "__main__":
    main()

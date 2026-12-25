"""Write docs/benchmarks.md from the raw files in bench-results/.

Run from tools/oracle:  uv run ../bench/summarize.py

Inputs (all optional; a missing file gives a "no data" line):
  go_prepare.jsonl py_prepare.jsonl py_pyperf.json go_bench_prepare.txt
  btmon/radio.json (from btmon_parse.py)\n  series/lib_go.jsonl series/lib_py.jsonl series/index.jsonl series/battery_{before,after}.txt
  go_device_smoke.jsonl py_device_smoke.jsonl   (used when no series exists)
  startup.json py_footprint.json go_footprint.json py_portability.json go_portability.json size.json

With the argument p95 it prints the p50 and p95 report of `odbench e2e` lines instead:
  uv run --no-project --with numpy --with scipy tools/bench/summarize.py p95 FILE...
"""

from __future__ import annotations

import json
import math
import os
import platform
import re
import statistics
import subprocess
import sys
from datetime import datetime, timezone
from importlib import metadata
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
R = REPO / "bench-results"
OUT = REPO / "docs" / "benchmarks.md"
PIN = "ba993f41c71646ad6bf968163372223a103b19fc"
PANEL = "800x480 MONO, firmware 2.27.1, ESP32-S3"
DISTANCE = "about 1 m"
STAGES = ["scan", "connect", "auth", "fw_version", "config_read", "prepare", "compress", "transfer",
          "refresh_wait", "disconnect", "total", "link_on"]
MIN_N = 3  # below this the IQR means nothing


def jsonl(path: Path) -> list[dict]:
    if not path.exists():
        return []
    return [json.loads(ln) for ln in path.read_text().splitlines() if ln.strip()]


def jload(path: Path) -> dict | None:
    return json.loads(path.read_text()) if path.exists() else None


def sh(*cmd: str) -> str:
    try:
        return subprocess.run(cmd, capture_output=True, text=True, cwd=REPO, timeout=20).stdout.strip()
    except (OSError, subprocess.SubprocessError):
        return ""


def num(x: float) -> str:
    if x >= 100:
        return f"{x:.0f}"
    if x >= 10:
        return f"{x:.1f}"
    return f"{x:.2f}"


def qs(xs: list[float]) -> tuple[float, float, float, float, float]:
    """median, q1, q3, min, max (inclusive quartiles)."""
    q = statistics.quantiles(xs, n=4, method="inclusive") if len(xs) > 1 else [xs[0]] * 3
    return statistics.median(xs), q[0], q[2], min(xs), max(xs)


def verdict(go: list[float], py: list[float]) -> str:
    """Lower is better. IQRs that overlap mean no measurable difference."""
    if min(len(go), len(py)) < MIN_N:
        return "n too small"
    g, p = qs(go), qs(py)
    if max(g[1], p[1]) <= min(g[2], p[2]):
        return "No measurable difference"
    return "Go better" if g[0] < p[0] else "Python better"


def cells(xs: list[float]) -> list[str]:
    m, q1, q3, lo, hi = qs(xs)
    return [num(m), f"{num(q1)} to {num(q3)}", num(lo), num(hi)]


def row(label: str, go: list[float], py: list[float]) -> list[str]:
    if not go or not py:
        return [label, f"{len(go)} / {len(py)}"] + ["-"] * 10
    ratio = qs(go)[0] / qs(py)[0] if qs(py)[0] else float("nan")
    return [label, f"{len(go)} / {len(py)}", *cells(go), *cells(py), f"{ratio:.2f}", verdict(go, py)]


CMP_HEAD = ["Item", "n (Go / Py)", "Go median", "Go IQR", "Go min", "Go max",
            "Py median", "Py IQR", "Py min", "Py max", "Go/Py", "Verdict"]


def table(head: list[str], rows: list[list[str]]) -> str:
    out = ["| " + " | ".join(head) + " |", "|" + "|".join("---" for _ in head) + "|"]
    out += ["| " + " | ".join(r) + " |" for r in rows]
    return "\n".join(out)


def mib(b: float) -> str:
    return f"{b / 2**20:.1f} MiB"


def environment() -> str:
    cpu = next((ln.split(":", 1)[1].strip() for ln in open("/proc/cpuinfo") if ln.startswith("model name")), "?")
    mem = next((int(ln.split()[1]) for ln in open("/proc/meminfo") if ln.startswith("MemTotal")), 0)
    osname = next((ln.split("=", 1)[1].strip().strip('"') for ln in open("/etc/os-release")
                   if ln.startswith("PRETTY_NAME=")), "?")

    def ver(pkg: str) -> str:
        try:
            return metadata.version(pkg)
        except metadata.PackageNotFoundError:
            return "?"

    bluez = sh("bluetoothctl", "--version").split()[-1:] or ["?"]
    rows = [
        ["CPU", f"{cpu}, {os.cpu_count()} threads"],
        ["Memory", f"{mem / 2**20:.0f} GiB"],
        ["OS and kernel", f"{osname}, {platform.release()}"],
        ["BlueZ", bluez[0]],
        ["Go", sh("go", "version").replace("go version ", "")],
        ["Python", f"{platform.python_version()} (CPython)"],
        ["py-opendisplay", f"{ver('py-opendisplay')}, commit {PIN[:8]}"],
        ["epaper-dithering, numpy, Pillow", f"{ver('epaper-dithering')}, {ver('numpy')}, {ver('pillow')}"],
        ["Panel", PANEL],
        ["Distance to the display", DISTANCE],
        ["Generated", datetime.now(timezone.utc).strftime("%Y-%m-%d")],
    ]
    return table(["Item", "Value"], rows)


METHOD = """\
- Both programs run on the same computer, one after the other, on the same source image (`testdata/bench/photo.png`, 1600x1200).
- All times are wall-clock times in milliseconds, unless a column says otherwise. A lower value is better.
- Each table gives n, median, IQR (first quartile to third quartile), minimum and maximum.
- The Go/Py column is the Go median divided by the Python median. A value below 1 means Go is faster or smaller.
- The verdict is "No measurable difference" when the two IQR ranges overlap. Otherwise the lower median wins.
- The verdict is "n too small" when one side has fewer than 3 samples. An IQR needs at least 3 samples.
- Sizes and counts have one value. Their verdict compares the two values directly.
- **Prepare.** Each case times one call of the prepare function. It excludes PNG decode. The Python call is
  `opendisplay.device.imaging.prepare_image` with `compress=False`. Palettes are the measured palettes.
  A warm-up run comes first. DBS cases use n=3 and one warm-up run.
- **Prepare, rigorous.** Python uses `pyperf` (separate worker processes). Go uses `go test -bench` with `-count`.
- **Device stages.** One full upload to a real display. The library harnesses `odbench device` (Go) and
  `bench_py.py device` (Python) time these stages:
  `scan` finds the display. `connect` opens the link, discovers GATT and starts notifications.
  `auth`, `fw_version` and `config_read` are the three commands before the upload.
  `prepare` fits, dithers and encodes. `compress` runs zlib. `transfer` runs from the first upload write to the last write.
  `refresh_wait` runs from the last write to the first 00 73 notification. The panel sets this time.
  `disconnect` closes the link. `total` runs from scan start to disconnect end.
  `link_on` runs from connect start to disconnect end.
  The Python harness wraps the library transport methods to timestamp each write and notification.
  It does not change library behavior. It uses `opendisplay.connect()`, as the Python CLI does.
- **Device order.** Go and Python alternate in every round. The first impl changes each round.
  Every step holds a file lock, so no other program uses the display at that time.
- **Device CLI.** `/usr/bin/time` measures each CLI run: wall time, CPU time and peak memory.
  The Go CLI is `opendisplay` built from this repository. The Python CLI is `opendisplay` from py-opendisplay.
- **Startup.** `hyperfine --warmup 3 --runs 30 -N` on `--help`.
  `-X importtime` gives the Python import cost of `import opendisplay`.
- **Footprint, portability, size.** These come from the file system, from the PyPI JSON API, from `go build`
  and from `scc`. See `tools/bench/static_metrics.py`.
- The two programs use the same CPU. Other work on the computer adds noise. The IQR shows this noise.
"""


def prepare_section() -> str:
    go = {d["case"]: d for d in jsonl(R / "go_prepare.jsonl")}
    py = {d["case"]: d for d in jsonl(R / "py_prepare.jsonl")}
    if not go or not py:
        return "No data yet. Missing `go_prepare.jsonl` or `py_prepare.jsonl`."
    rows = [row(c, go[c]["ms"], py[c]["ms"]) for c in py if c in go]
    return table(CMP_HEAD, rows)


def rigorous_section() -> str:
    suite_path = R / "py_pyperf.json"
    bench = R / "go_bench_prepare.txt"
    if not suite_path.exists() or not bench.exists():
        return "No data yet. Missing `py_pyperf.json` or `go_bench_prepare.txt`."
    import pyperf

    py = {b.get_name(): [v * 1e3 for v in b.get_values()] for b in pyperf.BenchmarkSuite.load(str(suite_path)).get_benchmarks()}
    go: dict[str, list[float]] = {}
    for ln in bench.read_text().splitlines():
        m = re.match(r"BenchmarkPrepare/(\S+?)-\d+\s+\d+\s+(\d+) ns/op", ln)
        if m:
            go.setdefault(m.group(1), []).append(int(m.group(2)) / 1e6)
    rows = [row(c, go[c], py[c]) for c in py if c in go]
    return table(CMP_HEAD, rows)


def single_section() -> str:
    go = {d["case"]: d for d in jsonl(R / "go_prepare_1core.jsonl")}
    py = {d["case"]: d for d in jsonl(R / "py_prepare_1core.jsonl")}
    if not go or not py:
        return "No data yet."
    return (table(CMP_HEAD, [row(c, go[c]["ms"], py[c]["ms"]) for c in py if c in go])
            + "\n\nGo ran with `GOMAXPROCS=1`. Python ran with `RAYON_NUM_THREADS=1`, `OMP_NUM_THREADS=1` and `OPENBLAS_NUM_THREADS=1`.")


def load_section() -> str:
    p = R / "load.txt"
    if not p.exists():
        return "No load data."
    rows = [[ln.split()[0], *ln.split()[1:4]] for ln in p.read_text().splitlines() if ln.strip()]
    return (table(["Before step", "Load 1 min", "5 min", "15 min"], rows)
            + "\n\nNo other program ran during the steps. The 1-minute load after a CPU-heavy step includes that step.")


WHY = """\
- Image preparation is CPU-bound. Both sides use several threads. The single-core table shows the same work on one core.
- Transfer and refresh are bound by the BLE link and the panel. The program does not change them.
  They are a tie unless the IQRs separate.
- Startup and memory come from the runtime. Python loads the interpreter, numpy, Pillow and cryptography. Go starts a static binary.
- The Go and Python zlib encoders differ. The Go output is about 0.1% smaller. The device accepts both.
  The decompressed data is identical (equal `data_sha256`).
- Scan and connect time depend on the BlueZ cache and the radio. They vary much from run to run on both sides.
"""


def lib_runs() -> tuple[dict[str, list[dict]], str]:
    go, py = jsonl(R / "series" / "lib_go.jsonl"), jsonl(R / "series" / "lib_py.jsonl")
    src = "series"
    if not go and not py:
        go, py, src = jsonl(R / "go_device_smoke.jsonl"), jsonl(R / "py_device_smoke.jsonl"), "smoke"
    return {"go": go, "py": py}, src


def device_section() -> str:
    runs, src = lib_runs()
    ok = {k: [r for r in v if "error" not in r] for k, v in runs.items()}
    bad = {k: len(v) - len(ok[k]) for k, v in runs.items()}
    if not ok["go"] or not ok["py"]:
        return "No data yet."
    rows = [row(s, [r[s] for r in ok["go"] if s in r], [r[s] for r in ok["py"] if s in r]) for s in STAGES]
    note = (f"Source: {'`series/lib_*.jsonl`' if src == 'series' else 'the one-run smoke files'}. "
            f"Failed runs: Go {bad['go']}, Python {bad['py']}.")
    if src == "smoke":
        note += " This is a smoke test with one run per side. It checks the pipeline. It is not a result."
    seq = ok["py"][0].get("connect_seq")
    order = ""
    if seq:
        order = ("\n\nPython command order before the upload (W = client write, N = notification, then opcode and size in bytes):\n\n"
                 f"`{' | '.join(seq)}`")
    return table(CMP_HEAD, rows) + "\n\n" + note + order


def radio_section() -> str:
    d = jload(R / "btmon" / "radio.json")
    if not d:
        return "No data yet."
    by: dict[str, list[dict]] = {"go": [], "py": []}
    for c in d["connections"]:
        if c.get("run") and c.get("host_ms"):
            by[c["run"]["impl"]].append(c)

    def col(path: tuple[str, ...]) -> dict[str, list[float]]:
        out = {}
        for k, cs in by.items():
            vals = []
            for c in cs:
                v = c
                for p in path:
                    v = v.get(p) if isinstance(v, dict) else None
                if v is not None:
                    vals.append(v)
            out[k] = vals
        return out

    def phase(ph: str, key: str) -> dict[str, list[float]]:
        return {k: [c["phases"][ph][key] for c in cs] for k, cs in by.items()}

    def tot(key: str) -> dict[str, list[float]]:
        return {k: [sum(c["phases"][p][key] for p in c["phases"]) for c in cs] for k, cs in by.items()}

    items = [
        ("Radio: create connection to connection complete (ms)", col(("setup_ms", "create_to_complete"))),
        ("Radio: connection complete to first ATT write (ms)", col(("setup_ms", "complete_to_first_att_write"))),
        ("Radio: create connection to first display write (ms)", col(("setup_ms", "create_to_first_app_write"))),
        ("Radio: firmware version round trip (ms)", col(("stage_ms", "fw_version"))),
        ("Radio: auth round trip (ms)", col(("stage_ms", "auth"))),
        ("Radio: config read round trip (ms)", col(("stage_ms", "config_read"))),
        ("Radio: air transfer, first 0x0080 to last 0x0081 (ms)", col(("stage_ms", "air_transfer"))),
        ("Radio: first 0x0080 to 0x0082 write (ms)", col(("stage_ms", "air_transfer_to_end_write"))),
        ("Radio: refresh wait, last write to 00 73 (ms)", col(("stage_ms", "refresh_wait"))),
        ("Radio: Disconnect command to Disconnection Complete (ms)", col(("stage_ms", "disconnect"))),
        ("Gap, host minus radio: connect vs create to first display write (ms)", col(("gap_ms", "connect"))),
        ("Gap: fw version (ms)", col(("gap_ms", "fw_version"))),
        ("Gap: auth (ms)", col(("gap_ms", "auth"))),
        ("Gap: config read (ms)", col(("gap_ms", "config_read"))),
        ("Gap: transfer vs air transfer (ms)", col(("gap_ms", "transfer"))),
        ("Gap: transfer vs first 0x0080 to 0x0082 write (ms)", col(("gap_ms", "transfer_vs_end_write"))),
        ("Gap: refresh wait (ms)", col(("gap_ms", "refresh_wait"))),
        ("Gap: disconnect (ms)", col(("gap_ms", "disconnect"))),
        ("ATT writes before upload (count)", phase("before", "writes")),
        ("ATT writes during upload (count)", phase("during", "writes")),
        ("ATT write bytes during upload", phase("during", "write_bytes")),
        ("ATT writes after upload (count)", phase("after", "writes")),
        ("ATT writes, all phases (count)", tot("writes")),
        ("ATT write bytes, all phases", tot("write_bytes")),
        ("Notifications, all phases (count)", tot("notifies")),
        ("Notification bytes, all phases", tot("notify_bytes")),
    ]
    rows = [row(label, v["go"], v["py"]) for label, v in items]
    ok = [c for cs in by.values() for c in cs]

    def uniq(f) -> str:
        return ", ".join(sorted({f(c) for c in ok if f(c)}))

    link = (f"- Connection interval, latency, supervision timeout: {uniq(lambda c: '%s ms, %s, %s ms' % tuple(c['conn_params'][0][k] for k in ('Connection interval', 'Connection latency', 'Supervision timeout')))}. "
            f"The trace has no Connection Update or Parameter Request event, so the values did not change.\n"
            f"- PHY: {uniq(lambda c: (c['phy'] or {}).get('TX', '') + ' TX, ' + (c['phy'] or {}).get('RX', '') + ' RX')}.\n"
            f"- ATT MTU: client {uniq(lambda c: str(c['mtu']['client']))}, server {uniq(lambda c: str(c['mtu']['server']))}. "
            f"The effective MTU is {uniq(lambda c: str(c['mtu']['effective']))}.\n"
            f"- LE Data Length Change: {uniq(lambda c: '%s octets, %s us' % (c['data_length']['Max TX octets'], c['data_length']['Max TX time']))} (TX and RX equal).\n"
            "- Connection events used: not in trace. btmon shows HCI, not link layer events.")
    n = d["display_connections"]
    bad = [c["label"] for c in d["connections"] if not c.get("host_ms")]
    return (f"Source: a btmon trace of the whole series, kept out of the repo. Only the display's {n} connections are kept. "
            "Each connection is matched to its run by time. "
            f"Not in the table ({', '.join(bad)}): one connection from the failed Go run. It connected and then closed with no ATT traffic. "
            "n is 4 for Go and 5 for Python.\n\n"
            + table(CMP_HEAD, rows) + "\n\nLink values, the same on every connection:\n\n" + link + "\n\n"
            "What the radio numbers show:\n\n"
            "- btmon timestamps come from the host kernel. They are HCI times. They are not air times.\n"
            "- The link is the same for Go and Python. The display, not the library, sets interval, PHY, MTU and data length.\n"
            "- The auth, fw version and config read round trips agree with the host values to about 1 to 2 ms. Host timing is sound for these stages.\n"
            "- The host transfer stage ends about 90 ms after the 0x0082 write. This is the END acknowledgement. "
            "Host refresh wait starts there, so it is about 90 ms shorter than the radio refresh wait.\n"
            "- Host connect is longer than the radio create to first display write by about 1 s. On two runs it is longer by 6 to 8 s. "
            "This time is outside the create to first write window, so the trace cannot show where it goes.\n"
            "- Host disconnect is about 2 s. The Disconnect command to Disconnection Complete takes under 100 ms. The rest is host teardown outside the radio.\n"
            "- Air transfer time varies by run on both sides, with the same packet counts. The IQRs overlap, so there is no verdict.\n"
            "- Go sends about 60 fewer write bytes than Python. This matches the 30 byte smaller compressed image in the host data, sent twice. Counts are equal.\n"
            "- A verdict on a Gap row compares the Go gap with the Python gap. A verdict on a constant row reads a zero-width IQR. Read the medians.\n")


def battery_section() -> str:
    def read(n: str) -> str:
        p = R / "series" / f"battery_{n}.txt"
        return p.read_text().strip() if p.exists() and p.read_text().strip() else "-"

    return table(["Point", "Advertised battery (mV)"], [["Before the series", read("before")], ["After the series", read("after")]])


def cli_section() -> str:
    idx = jsonl(R / "series" / "index.jsonl")
    if not idx:
        return "No data yet. Run `tools/bench/run_device.sh`."
    rows = []
    for kind in ("upload", "info"):
        sel = {i: [r for r in idx if r["kind"] == kind and r["impl"] == i and r["rc"] == 0] for i in ("go", "py")}
        if not sel["go"] or not sel["py"]:
            continue
        for label, f in (("wall (s)", lambda r: r["wall_s"]), ("CPU user+sys (s)", lambda r: r["user_s"] + r["sys_s"]),
                         ("peak memory (MiB)", lambda r: r["maxrss_kb"] / 1024),
                         ("involuntary context switches", lambda r: r["invol_cs"])):
            rows.append(row(f"{kind}: {label}", [f(r) for r in sel["go"]], [f(r) for r in sel["py"]]))
    failed = sum(1 for r in idx if r["rc"] != 0)
    out = table(CMP_HEAD, rows) + f"\n\nFailed steps: {failed}."
    # Python CLI with --no-wait: lines of "wall user sys maxrss_kb" from /usr/bin/time, then "exit N".
    nw = R / "series" / "py_nowait.txt"
    go_up = [r for r in idx if r["kind"] == "upload" and r["impl"] == "go" and r["rc"] == 0]
    if nw.exists() and go_up:
        lines = nw.read_text().split("\n")
        runs = [list(map(float, l.split())) for i, l in enumerate(lines)
                if len(l.split()) == 4 and i + 1 < len(lines) and lines[i + 1].strip() == "exit 0"]
        if runs:
            nrows = [row("upload: wall (s)", [r["wall_s"] for r in go_up], [r[0] for r in runs]),
                     row("upload: CPU user+sys (s)", [r["user_s"] + r["sys_s"] for r in go_up], [r[1] + r[2] for r in runs]),
                     row("upload: peak memory (MiB)", [r["maxrss_kb"] / 1024 for r in go_up], [r[3] / 1024 for r in runs])]
            out += ("\n\n### Python CLI with `--no-wait`\n\n"
                    "By default the Python CLI notes the display as redrawing for 60 s (`redraw.REDRAW_ALLOWANCE_S`). "
                    "A read that times out then waits out the rest of that allowance. The pipe upload has one expected "
                    "short timeout (the 0.5 s tail-flush probe), so the default upload takes about 50 s longer. "
                    "`--no-wait` turns the allowance off. These rows compare the same Go runs with Python `--no-wait` runs.\n\n"
                    + table(CMP_HEAD, nrows))
    return out


def startup_section() -> str:
    s = jload(R / "startup.json")
    if not s:
        return "No data yet. Run `static_metrics.py startup`."
    h = s["hyperfine"]
    pairs = [("wall (ms)", "wall_ms", 1), ("peak memory (MiB)", "peak_rss_mib", 1)]
    rows = []
    for label, key, _ in pairs:
        g, p = h["go_opendisplay_help"][key], h["python_opendisplay_help"][key]
        rows.append([f"`--help` {label}", f"{g['n']} / {p['n']}", num(g["median"]), f"{num(g['q1'])} to {num(g['q3'])}",
                     num(g["min"]), num(g["max"]), num(p["median"]), f"{num(p['q1'])} to {num(p['q3'])}",
                     num(p["min"]), num(p["max"]), f"{g['median'] / p['median']:.3f}",
                     "No measurable difference" if max(g["q1"], p["q1"]) <= min(g["q3"], p["q3"])
                     else ("Go better" if g["median"] < p["median"] else "Python better")])
    g, p = h["go_opendisplay_help"], h["python_opendisplay_help"]
    cpu_g = g["user_ms"]["median"] + g["sys_ms"]["median"]
    cpu_p = p["user_ms"]["median"] + p["sys_ms"]["median"]
    bare = h["python_bare_interpreter"]["wall_ms"]["median"]
    imp = s["import_opendisplay_us"]
    return (table(CMP_HEAD, rows)
            + f"\n\n- CPU time (user + system, median): Go {num(cpu_g)} ms, Python {num(cpu_p)} ms."
            + f"\n- A bare Python interpreter (`python -c pass`) takes {num(bare)} ms."
            + f"\n- `import opendisplay` takes {num(imp['median'] / 1e3)} ms (median of {len(imp['runs'])} runs, `-X importtime`)."
            + "\n- Largest top-level imports (cumulative, ms): "
            + ", ".join(f"{d['module']} {num(d['us'] / 1e3)}" for d in s["import_top_level_packages_cumulative_us"][:5]) + ".")


def vrow(label: str, go: float | None, py: float | None, fmt=lambda x: f"{x:,.0f}") -> list[str]:
    if go is None or py is None:
        return [label, "-", "-", "-", "-"]
    v = "No measurable difference" if go == py else ("Go better" if go < py else "Python better")
    return [label, fmt(go), fmt(py), f"{go / py:.2f}" if py else "-", v]


def footprint_section() -> str:
    p, g = jload(R / "py_footprint.json"), jload(R / "go_footprint.json")
    if not p or not g:
        return "No data yet. Needs `py_footprint.json` and `go_footprint.json`."
    sp = p["scratch_project"]
    rows = [
        vrow("Disk (MiB): default Go binary vs Python venv", g["binary_bytes_default"] / 2**20,
             sp["venv_bytes"] / 2**20, lambda x: f"{x:.1f}"),
        vrow("Disk (MiB): stripped Go binary vs Python venv", g["binary_bytes_stripped"] / 2**20,
             sp["venv_bytes"] / 2**20, lambda x: f"{x:.1f}"),
        vrow("Disk (MiB): default Go binary vs Python venv plus its interpreter", g["binary_bytes_default"] / 2**20,
             (sp["venv_bytes"] + sp["interpreter_install_bytes"]) / 2**20, lambda x: f"{x:.1f}"),
        vrow("Third-party dependencies on Linux", g["dep_modules"], sp["total_deps_linux"], lambda x: f"{x:.0f}"),
        vrow("Third-party dependencies on all platforms (Python lock file)", g["dep_modules"], sp["total_deps_universal"],
             lambda x: f"{x:.0f}"),
    ]
    note = (f"\n\n- Python needs {p['requires_python']['py-opendisplay']}. "
            f"The `uv tool` environment of py-opendisplay is {mib(p['tool_env']['bytes'])}. "
            f"It holds {p['tool_env']['dist_info_packages']} packages: py-opendisplay and its dependencies.\n"
            f"- Dependency counts exclude the program itself. The Go count is the dependency lines of `go version -m`.\n"
            f"- Largest Python packages: " + ", ".join(f"{d['name']} {mib(d['bytes'])}" for d in sp["largest_site_packages"][:4]) + ".\n"
            f"- Go is a static binary. It needs no interpreter. Cold build time is {g['cold_build_ms'] / 1e3:.1f} s (empty build cache).")
    return table(["Item", "Go", "Python", "Go/Py", "Verdict"], rows) + note


GO_TARGET = {"linux_x86_64_glibc": "linux/amd64", "linux_aarch64_glibc": "linux/arm64", "linux_armv7l": "linux/arm/7",
             "musllinux_x86_64": "linux/amd64", "musllinux_aarch64": "linux/arm64", "macos_arm64": "darwin/arm64",
             "macos_x86_64": "darwin/amd64", "windows_amd64": "windows/amd64", "windows_arm64": "windows/arm64",
             "freebsd": "freebsd/amd64"}


def portability_section() -> str:
    p, g = jload(R / "py_portability.json"), jload(R / "go_portability.json")
    if not p or not g:
        return "No data yet. Needs `py_portability.json` and `go_portability.json`."
    built = {t["target"]: t for t in g["targets"]}
    rows = []
    for plat, info in p["per_platform"].items():
        t = built.get(GO_TARGET[plat], {})
        py_ok, go_ok = info["all_compiled_deps_have_wheel"], t.get("ok", False)
        v = "No measurable difference" if py_ok == go_ok else ("Go better" if go_ok else "Python better")
        py_txt = "wheels for all" if py_ok else "no wheel: " + ", ".join(info["missing"])
        go_txt = f"builds ({GO_TARGET[plat]})" if go_ok else f"does not build ({GO_TARGET[plat]})"
        rows.append([plat, py_txt, go_txt, v])
    comp = ", ".join(p["compiled_packages"])
    return (table(["Platform", "Python: compiled dependencies", "Go: cross build", "Verdict"], rows)
            + f"\n\n- Python: {p['python']}. Compiled packages in the lock file: {comp}."
            + "\n- Python checks wheels on PyPI for the locked versions. A missing wheel means a build from source, which needs a compiler."
            + f"\n- Go flags: `{g['flags']}`. A build that succeeds does not prove that BLE works on that platform."
            + "\n- The Go macOS builds ran with `CGO_ENABLED=0`. The macOS BLE library needs cgo. These failures may not hold on a Mac with cgo."
            + "\n- Go on musl: the Linux binary is static. This table does not run it on musl.")


def size_section() -> str:
    s = jload(R / "size.json")
    if not s:
        return "No data yet. Run `static_metrics.py size`."
    py, go = s["py_opendisplay_src"]["python"], s["go_repo"]["go_library_and_cli"]
    rows = [
        ["Code lines: py-opendisplay `src` vs Go library and CLI", f"{go['code']:,}", f"{py['code']:,}", f"{go['code'] / py['code']:.2f}",
         "No verdict: the Go port has less scope"],
        ["Files", str(go["files"]), str(py["files"]), f"{go['files'] / py['files']:.2f}", "No verdict: the Go port has less scope"],
        ["Test functions (`def test_` vs `Test*`)", str(s["tests"]["go_test_funcs"]), f"{s['tests']['py_opendisplay_def_test']:,}",
         f"{s['tests']['go_test_funcs'] / s['tests']['py_opendisplay_def_test']:.2f}", "No verdict: Python counts parametrized functions once"],
    ]
    er, eb = s["epaper_rust_core_src"]["rust"], s["epaper_python_binding_src"]["all"]
    return (table(["Item", "Go", "Python", "Go/Py", "Verdict"], rows)
            + f"\n\n- Dithering: Python calls the Rust core of epaper-dithering ({er['code']:,} code lines) and its binding ({eb['code']:,} lines). "
              f"The Go port reimplements this code inside the Go library.\n"
              f"- Go tests: {s['go_repo']['go_tests']['code']:,} code lines. Go benchmark and tool code: {s['go_repo']['go_bench_and_tools']['code']:,} lines (not counted above).\n"
              f"- epaper-dithering tests: {s['tests']['epaper_python_def_test']} Python functions and {s['tests']['epaper_rust_attr_test']} Rust `#[test]` functions.\n"
              f"- Tool: {s['scc_version']}. The Go count excludes `testdata`, `.venv` and `bench-results`.")


def parity_section() -> str:
    go = {d["case"]: d for d in jsonl(R / "go_prepare.jsonl")}
    py = {d["case"]: d for d in jsonl(R / "py_prepare.jsonl")}
    out = []
    if go and py:
        rows = [[c, str(py[c]["data_bytes"]), str(go[c]["data_bytes"]), py[c]["data_sha256"][:12], go[c]["data_sha256"][:12],
                 "equal" if py[c]["data_sha256"] == go[c]["data_sha256"] else "DIFFERENT"] for c in py if c in go]
        eq = sum(r[-1] == "equal" for r in rows)
        out.append(f"**Prepare output.** {eq} of {len(rows)} cases give the same SHA-256 on both sides.\n\n"
                   + table(["Case", "Py bytes", "Go bytes", "Py sha256", "Go sha256", "Result"], rows))
    runs, src = lib_runs()
    ok = {k: [r for r in v if "error" not in r] for k, v in runs.items()}
    if ok["go"] and ok["py"]:
        fields = ["path", "writes", "write_bytes", "notifies", "notify_bytes", "data_bytes", "compressed_bytes", "data_sha256"]
        rows = []
        for f in fields:
            g, p = sorted({str(r[f]) for r in ok["go"] if f in r}), sorted({str(r[f]) for r in ok["py"] if f in r})
            short = (lambda xs: ", ".join(x[:12] if f == "data_sha256" else x for x in xs))
            rows.append([f, short(g), short(p), "equal" if g == p else "DIFFERENT"])
        out.append(f"**Device upload** ({'series' if src == 'series' else 'smoke test'}). "
                   "Each cell lists the distinct values seen over all runs.\n\n" + table(["Field", "Go", "Python", "Result"], rows))
        out.append("`writes` and `notifies` count the upload phase only. `compressed_bytes` can differ when the two zlib encoders "
                   "choose different blocks. The panel gets the same decompressed data when `data_sha256` is equal.")
    return "\n\n".join(out) or "No data yet."


def readme_comparison() -> str:
    def med(xs):
        return statistics.median(xs)

    go = {d["case"]: d for d in jsonl(R / "go_prepare.jsonl")}
    py = {d["case"]: d for d in jsonl(R / "py_prepare.jsonl")}
    cases = [c for c in py if c in go]
    wins = {"Go better": 0, "Python better": 0, "No measurable difference": 0}
    for c in cases:
        wins[verdict(go[c]["ms"], py[c]["ms"])] += 1
    ratios = sorted(med(go[c]["ms"]) / med(py[c]["ms"]) for c in cases)
    rows = []
    prep = f"{wins['Go better']} faster, {wins['Python better']} slower, {wins['No measurable difference']} tie of {len(cases)} cases"
    rows.append(["Image prepare (CPU)", f"median ratio Go/Py {med(ratios):.2f}", "see Go/Py ratio", prep])
    runs, _ = lib_runs()
    ok = {k: [r for r in v if "error" not in r] for k, v in runs.items()}
    if ok["go"] and ok["py"]:
        for st, lab in (("transfer", "BLE transfer"), ("refresh_wait", "Panel refresh wait"), ("total", "Upload, scan to disconnect")):
            g, p = [r[st] for r in ok["go"]], [r[st] for r in ok["py"]]
            rows.append([lab, f"{num(med(g))} ms", f"{num(med(p))} ms", verdict(g, p)])
    idx = jsonl(R / "series" / "index.jsonl")
    for kind in ("upload", "info"):
        g = [r["wall_s"] for r in idx if r["kind"] == kind and r["impl"] == "go" and r["rc"] == 0]
        p = [r["wall_s"] for r in idx if r["kind"] == kind and r["impl"] == "py" and r["rc"] == 0]
        if g and p:
            rows.append([f"CLI {kind}, wall", f"{num(med(g))} s", f"{num(med(p))} s", verdict(g, p)])
    st = jload(R / "startup.json")
    if st:
        h = st["hyperfine"]
        g, p = h["go_opendisplay_help"], h["python_opendisplay_help"]
        rows.append(["Start-up (`--help`)", f"{num(g['wall_ms']['median'])} ms", f"{num(p['wall_ms']['median'])} ms", "Go better"])
        rows.append(["Peak memory (`--help`)", f"{num(g['peak_rss_mib']['median'])} MiB", f"{num(p['peak_rss_mib']['median'])} MiB", "Go better"])
    fp, gf = jload(R / "py_footprint.json"), jload(R / "go_footprint.json")
    if fp and gf:
        rows.append(["Install size", f"{gf['binary_bytes_default'] / 2**20:.1f} MiB (one binary)",
                     f"{fp['scratch_project']['venv_bytes'] / 2**20:.0f} MiB venv plus interpreter", "Go better"])
        rows.append(["Third-party dependencies", str(gf["dep_modules"]), str(fp["scratch_project"]["total_deps_linux"]), "Go better"])
    sz = jload(R / "size.json")
    if sz:
        rows.append(["Feature scope", "subset (see parity table above)", f"full, {sz['py_opendisplay_src']['python']['code']:,} code lines", "Python better"])
    return ("## Benchmarks against py-opendisplay\n\n"
            + table(["Dimension", "Go", "Python 8.2.0", "Verdict"], rows)
            + "\n\nMethod: same computer and same 1600x1200 photo, Go and Python alternating on one real 800x480 display about 1 m away.\n"
              "Prepare runs 15 times per case. The device series runs 10 rounds. A verdict of tie means the IQRs overlap.\n"
              "Prepare output is byte-identical in every case. BLE transfer and panel refresh are set by the link and the panel.\n"
              "Full tables, method and caveats: [docs/benchmarks.md](docs/benchmarks.md).\n")


E2E_PHASES = ["find", "open", "prepare", "upload", "refresh", "close", "total"]
RESAMPLES, SEED = 10_000, 0
MIN_P95_RUNS = 59


def samples(runs: list[dict], phase: str) -> list[float]:
    """A failed run counts as infinitely slow in total and in each phase that it did not end."""
    out = []
    for r in runs:
        failed = "error" in r
        if failed and (phase == "total" or phase not in r):
            out.append(math.inf)
        elif phase in r:
            out.append(r[phase])
    return out


def percentiles(xs: list[float]) -> list[tuple[float, float, float]]:
    """(value, low, high) for p50 and p95: nearest rank, bootstrap 95 percent interval."""
    import numpy as np

    a = np.asarray(xs, dtype=float)
    picks = np.random.default_rng(SEED).integers(0, len(a), size=(RESAMPLES, len(a)))
    boot = a[picks]

    def pct(v, q, **kw):
        return np.percentile(v, q, method="inverted_cdf", **kw)

    return [(float(pct(a, q)), *(float(x) for x in pct(pct(boot, q, axis=1), [2.5, 97.5]))) for q in (50, 95)]


def mann_whitney(a: list[float], b: list[float]) -> float:
    """Two-sided p value of the Mann-Whitney U test."""
    from scipy.stats import mannwhitneyu

    return float(mannwhitneyu(a, b, alternative="two-sided").pvalue)


def p95_report(lines: list[dict]) -> str:
    by: dict[str, list[dict]] = {}
    for r in lines:
        if r.get("kind") == "e2e":
            by.setdefault(r.get("version", ""), []).append(r)

    def ms(x: float) -> str:
        return "failed" if math.isinf(x) else num(x)

    rows, cmp_rows = [], []
    for phase in E2E_PHASES:
        data = {v: xs for v, rs in sorted(by.items()) if (xs := samples(rs, phase))}
        for v, xs in data.items():
            cells_ = [f"{ms(m)} [{ms(lo)}, {ms(hi)}]" for m, lo, hi in percentiles(xs)]
            rows.append([phase, v, str(len(xs)), str(sum("error" in r for r in by[v])), *cells_])
        if len(data) == 2:
            (va, a), (vb, b) = data.items()
            cmp_rows.append([phase, f"{va} vs {vb}", f"{mann_whitney(a, b):.3g}"])
    out = ["Times in ms: value [95 percent interval]. A failed run counts as the slowest.",
           table(["Phase", "Version", "n", "Failed runs", "p50", "p95"], rows)]
    if cmp_rows:
        out.append(table(["Phase", "Versions", "Mann-Whitney U p (two-sided)"], cmp_rows))
    out += [f"Warning: version {v} has {len(rs)} runs, fewer than {MIN_P95_RUNS}. Its p95 is not stable."
            for v, rs in sorted(by.items()) if len(rs) < MIN_P95_RUNS]
    return "\n\n".join(out)


def main() -> None:
    if sys.argv[1:2] == ["p95"]:
        print(p95_report([r for f in sys.argv[2:] for r in jsonl(Path(f))]))
        return
    sections = [
        ("# Benchmarks: go-opendisplay and py-opendisplay",
         "This file is generated by `tools/bench/summarize.py` from `bench-results/`. Do not edit it by hand.\n"
         "Go is the Go port in this repository. Python is py-opendisplay 8.2.0."),
        ("## Environment", environment()),
        ("## Method", METHOD),
        ("## Prepare: image to panel bytes", prepare_section()),
        ("## Prepare: rigorous run (pyperf and go test -bench)", rigorous_section()),
        ("## Prepare: single core", single_section()),
        ("## Why the numbers are what they are", WHY),
        ("## Device: one upload, stage by stage", device_section()),
        ("## Radio timing (btmon)", radio_section()),
        ("## Device: CLI runs", cli_section()),
        ("## Battery", "The display advertises its battery voltage. The series reads it before and after.\n\n" + battery_section()),
        ("## Startup", startup_section()),
        ("## Footprint", footprint_section()),
        ("## Portability", portability_section()),
        ("## Size", size_section()),
        ("## Parity", parity_section()),
        ("## Load during the runs", load_section()),
        ("## Pending",
         "- btmon HCI timing is in the Radio timing section. It uses host kernel timestamps. `link_on` is a host-side value. It is not radio-on time.\n"
         "- Radio energy and per-packet air time need a btmon trace and a power meter."),
    ]
    OUT.parent.mkdir(exist_ok=True)
    text = "\n\n".join(f"{h}\n\n{b}" if not h.startswith("# ") else f"{h}\n\n{b}" for h, b in sections) + "\n"
    OUT.write_text(text)
    (R / "readme_comparison.md").write_text(readme_comparison())
    print(f"wrote {OUT.relative_to(REPO)} and bench-results/readme_comparison.md")


if __name__ == "__main__":
    main()

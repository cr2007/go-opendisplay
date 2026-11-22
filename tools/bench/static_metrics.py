"""Static metrics for the Go vs Python benchmark: startup, footprint, portability, size.

Run from tools/oracle:
  uv run ../bench/static_metrics.py startup
  uv run ../bench/static_metrics.py footprint --foot-dir DIR
  uv run ../bench/static_metrics.py portability --foot-dir DIR
  uv run ../bench/static_metrics.py size --upstream DIR

--foot-dir holds a scratch uv project. The footprint command creates it when it is missing.
--upstream holds clones of py-opendisplay and epaper-dithering (read only).
Each command writes one JSON file under bench-results/. Home paths are scrubbed from it.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import statistics
import subprocess
import sys
import tempfile
import tomllib
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
ORACLE = REPO / "tools" / "oracle"
OUT = REPO / "bench-results"
PIN = "ba993f41c71646ad6bf968163372223a103b19fc"
SPEC = f"py-opendisplay[cli] @ git+https://github.com/OpenDisplay/py-opendisplay@{PIN}"


def sh(cmd: list[str], cwd: Path | None = None, check: bool = True) -> str:
    r = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True)
    if check and r.returncode:
        sys.exit(f"{' '.join(cmd[:3])} failed: {r.stderr[-400:]}")
    return r.stdout + r.stderr if not check else r.stdout


def dump(name: str, obj: dict) -> None:
    OUT.mkdir(exist_ok=True)
    text = json.dumps(obj, indent=1)
    text = text.replace(str(Path.home()), "~")
    (OUT / name).write_text(text + "\n")
    print(f"wrote bench-results/{name}", file=sys.stderr)


def du(path: Path) -> int:
    """Apparent size in bytes of all files under path (symlinks not followed)."""
    total = 0
    for p, _, files in os.walk(path):
        for f in files:
            fp = os.path.join(p, f)
            if not os.path.islink(fp):
                total += os.path.getsize(fp)
    return total


def stats(xs: list[float]) -> dict:
    q = statistics.quantiles(xs, n=4, method="inclusive") if len(xs) > 1 else [xs[0]] * 3
    return {"n": len(xs), "median": statistics.median(xs), "q1": q[0], "q3": q[2], "min": min(xs), "max": max(xs),
            "mean": statistics.fmean(xs)}


# --------------------------------------------------------------------------- startup


def startup(_: argparse.Namespace) -> None:
    tmp = Path(tempfile.mkdtemp())
    gobin = tmp / "od"
    sh(["go", "build", "-o", str(gobin), "./cmd/opendisplay"], cwd=REPO)
    hf = tmp / "hf.json"
    # uv run puts the oracle venv first on PATH; that venv has no rich, so name the tool binary.
    pybin = Path(sh(["uv", "tool", "dir"]).strip()) / "py-opendisplay" / "bin" / "opendisplay"
    # -N: no shell, so the 2 ms Go start is not buried in shell start-up.
    sh(["hyperfine", "--warmup", "3", "--runs", "30", "-N", "--export-json", str(hf),
        "-n", "python: opendisplay --help", f"{pybin} --help",
        "-n", "go: opendisplay --help", f"{gobin} --help",
        "-n", "python: bare interpreter", f"{ORACLE / '.venv' / 'bin' / 'python'} -c pass"])
    res = {}
    labels = ["python_opendisplay_help", "go_opendisplay_help", "python_bare_interpreter"]
    for label, r in zip(labels, json.loads(hf.read_text())["results"], strict=True):
        m = r["measurements"]
        res[label] = {
            "wall_ms": stats([x["time_wall_clock"]["value"] * 1e3 for x in m]),
            "user_ms": stats([x["time_user"]["value"] * 1e3 for x in m]),
            "sys_ms": stats([x["time_system"]["value"] * 1e3 for x in m]),
            "peak_rss_mib": stats([x["memory_peak_resident"]["value"] / 2**20 for x in m]),
        }
    totals, last = [], ""
    for _ in range(5):
        last = sh(["uv", "run", "python", "-X", "importtime", "-c", "import opendisplay"], cwd=ORACLE, check=False)
        top = [ln for ln in last.splitlines() if re.search(r"\|\s+opendisplay$", ln)]
        totals.append(int(top[-1].split("|")[1]))
    rows = []
    for ln in last.splitlines():
        m = re.match(r"import time:\s+(\d+) \|\s+(\d+) \|\s*(\S+)", ln)
        if m and "." not in m.group(3) and m.group(3) != "opendisplay":  # top-level packages only
            rows.append((int(m.group(2)), m.group(3)))
    dump("startup.json", {
        "go_binary_bytes": gobin.stat().st_size,
        "hyperfine": res,
        "import_opendisplay_us": {"runs": totals, "median": statistics.median(totals)},
        "import_top_level_packages_cumulative_us": [{"module": n, "us": u} for u, n in sorted(rows, reverse=True)[:10]],
        "notes": "hyperfine: --warmup 3 --runs 30 -N. importtime: uv run python -X importtime, 5 runs, cumulative microseconds.",
    })


# --------------------------------------------------------------------------- footprint


def parse_tree(text: str) -> list[tuple[int, str]]:
    out = []
    for ln in text.splitlines():
        m = re.match(r"^((?:│   |    )*)(?:├── |└── )([A-Za-z0-9_.\-]+)(?:\[[^\]]*\])? v", ln)
        if m:
            out.append((len(m.group(1)) // 4, m.group(2)))
    return out


def ensure_foot(d: Path) -> None:
    if (d / "pyproject.toml").exists():
        return
    d.mkdir(parents=True, exist_ok=True)
    sh(["uv", "init", "--bare"], cwd=d)
    (d / ".python-version").write_text("3.13\n")
    sh(["uv", "add", SPEC], cwd=d)


def footprint(a: argparse.Namespace) -> None:
    foot = Path(a.foot_dir)
    ensure_foot(foot)
    tool = Path(sh(["uv", "tool", "dir"]).strip()) / "py-opendisplay"
    site = next(tool.glob("lib/python*/site-packages"))
    tool_pkgs = sorted(p.name.split("-")[0] for p in site.glob("*.dist-info"))
    universal = parse_tree(sh(["uv", "tree", "--universal"], cwd=foot))
    linux = parse_tree(sh(["uv", "tree"], cwd=foot))
    venv = foot / ".venv"
    vsite = next(venv.glob("lib/python*/site-packages"))
    meta = (next(vsite.glob("py_opendisplay-*.dist-info")) / "METADATA").read_text()
    req = re.search(r"^Requires-Python: (.+)$", meta, re.M).group(1)
    emeta = (next(vsite.glob("epaper_dithering-*.dist-info")) / "METADATA").read_text()
    biggest = sorted(((du(p), p.name) for p in vsite.iterdir() if p.is_dir() and not p.name.endswith(".dist-info")),
                     reverse=True)[:6]
    locked = tomllib.loads((foot / "uv.lock").read_text())["package"]
    def uniq(rows, depth=None):
        return sorted({n for d, n in rows if n != "py-opendisplay" and (depth is None or d == depth)})
    dump("py_footprint.json", {
        "tool_env": {"bytes": du(tool), "dist_info_packages": len(tool_pkgs), "packages": tool_pkgs},
        "scratch_project": {
            "spec": SPEC,
            "venv_bytes": du(venv),
            "interpreter_install_bytes": du((venv / "bin" / "python").resolve().parents[1]),
            "interpreter": sh([str(venv / "bin" / "python"), "-V"]).strip(),
            "direct_deps": uniq(universal, 1),
            "direct_dep_count": len(uniq(universal, 1)),
            "total_deps_linux": len(uniq(linux)),
            "total_deps_universal": len(uniq(universal)),
            "lock_packages_excluding_project_and_self": len(locked) - 2,
            "largest_site_packages": [{"name": n, "bytes": b} for b, n in biggest],
        },
        "requires_python": {"py-opendisplay": req,
                            "epaper-dithering": re.search(r"^Requires-Python: (.+)$", emeta, re.M).group(1)},
        "notes": "direct = deps of py-opendisplay[cli]; total = unique packages below it, without py-opendisplay.",
    })


# --------------------------------------------------------------------------- portability

PLATFORMS = {
    "linux_x86_64_glibc": r"manylinux(1|2010|2014|_\d+_\d+)_x86_64",
    "linux_aarch64_glibc": r"manylinux(2014|_\d+_\d+)_aarch64",
    "linux_armv7l": r"manylinux(2014|_\d+_\d+)_armv7l",
    "musllinux_x86_64": r"musllinux_\d+_\d+_x86_64",
    "musllinux_aarch64": r"musllinux_\d+_\d+_aarch64",
    "macos_arm64": r"macosx_\d+_\d+_(arm64|universal2)",
    "macos_x86_64": r"macosx_\d+_\d+_(x86_64|universal2|intel|fat64|fat32)",
    "windows_amd64": r"win_amd64",
    "windows_arm64": r"win_arm64",
    "freebsd": r"freebsd_.+",
}
PY_MINOR = 13  # CPython 3.13, the oracle interpreter


def py_ok(pytag: str, abi: str) -> bool:
    for t in pytag.split("."):
        m = re.fullmatch(r"cp3(\d+)", t)
        if m:
            n = int(m.group(1))
            if abi == "abi3" and n <= PY_MINOR or n == PY_MINOR and abi in (f"cp3{n}", "none"):
                return True
        elif re.fullmatch(r"py3\d*", t) and abi == "none":
            return True
    return False


def wheel_parts(fn: str) -> tuple[str, str, list[str]]:
    *_, pytag, abi, plat = fn[:-4].split("-")
    return pytag, abi, plat.split(".")


def reachable(locked: list[dict]) -> dict[str, set[str]]:
    """Which of linux, darwin and win32 reach each locked package from py-opendisplay[cli]."""
    by = {p["name"]: p for p in locked}
    root = by["py-opendisplay"]
    seeds = [d["name"] for d in root["dependencies"]] + [d["name"] for d in root["optional-dependencies"]["cli"]]
    need: dict[str, set[str]] = {}
    for plat in ("linux", "darwin", "win32"):
        todo, seen = list(seeds), set()
        while todo:
            n = todo.pop()
            if n in seen:
                continue
            seen.add(n)
            for d in by[n].get("dependencies", []):
                mk = re.search(r"sys_platform == '(\w+)'", d.get("marker", ""))
                if not mk or mk.group(1) == plat:
                    todo.append(d["name"])
        for n in seen:
            need.setdefault(n, set()).add(plat)
    return need


def portability(a: argparse.Namespace) -> None:
    foot = Path(a.foot_dir)
    ensure_foot(foot)
    locked = tomllib.loads((foot / "uv.lock").read_text())["package"]
    need = reachable(locked)
    pkgs = {}
    for p in locked:
        if p["name"] not in need:
            continue
        raw = sh(["curl", "-sf", f"https://pypi.org/pypi/{p['name']}/{p['version']}/json"])
        urls = json.loads(raw)["urls"]
        wheels = [u["filename"] for u in urls if u["packagetype"] == "bdist_wheel"]
        parts = [(w, *wheel_parts(w)) for w in wheels]
        compiled = any(plat != ["any"] for _, _, _, plat in parts)
        entry = {"version": p["version"], "needed_on": sorted(need[p["name"]]), "compiled": compiled,
                 "sdist": any(u["packagetype"] == "sdist" for u in urls), "wheel_count": len(wheels)}
        if compiled:
            entry["wheel"] = {}
            for name, rx in PLATFORMS.items():
                hits = sorted({t for _, py, abi, plat in parts if py_ok(py, abi) for t in plat if re.fullmatch(rx, t)})
                entry["wheel"][name] = bool(hits)
            entry["python_tag_example"] = parts[0][1] + "-" + parts[0][2]
        pkgs[p["name"]] = entry
    comp = {n: e for n, e in pkgs.items() if e["compiled"]}
    matrix = {}
    for plat in PLATFORMS:
        # A package only counts for a platform when that platform's dependency tree needs it.
        key = {"macos": "darwin", "windows": "win32"}.get(plat.split("_")[0], "linux")
        if plat == "freebsd":  # no backend marker applies: count the packages every platform needs
            needed = [n for n, e in comp.items() if len(e["needed_on"]) == 3]
        else:
            needed = [n for n, e in comp.items() if key in e["needed_on"]]
        missing = [n for n in needed if not comp[n]["wheel"][plat]]
        matrix[plat] = {"all_compiled_deps_have_wheel": not missing, "missing": missing}
    dump("py_portability.json", {
        "python": f"CPython 3.{PY_MINOR}",
        "source": "PyPI JSON API per package and locked version; wheels only, glibc/macOS minimum versions ignored",
        "compiled_packages": sorted(comp),
        "pure_packages": sorted(n for n in pkgs if n not in comp),
        "per_package": pkgs,
        "per_platform": matrix,
        "notes": "freebsd: PyPI accepts no freebsd wheels, so a FreeBSD install builds every compiled package from sdist. "
                 "bleak ships Linux (BlueZ), macOS and Windows backends only, so FreeBSD has no BLE backend at all.",
    })


# --------------------------------------------------------------------------- size


def scc(path: Path, extra: list[str] | None = None) -> list[dict]:
    out = sh(["scc", "--by-file", "-f", "json", *(extra or []), "."], cwd=path)
    return json.loads(out)


def slice_sum(langs: list[dict], keep=lambda f: True, lang: str | None = None) -> dict:
    tot = {"files": 0, "lines": 0, "code": 0, "comment": 0, "blank": 0, "complexity": 0}
    for L in langs:
        if lang and L["Name"] != lang:
            continue
        for f in L["Files"]:
            if keep(f["Location"]):
                tot["files"] += 1
                tot["lines"] += f["Lines"]
                tot["code"] += f["Code"]
                tot["comment"] += f["Comment"]
                tot["blank"] += f["Blank"]
                tot["complexity"] += f["Complexity"]
    return tot


def count_defs(root: Path, pat: str, glob: str) -> int:
    rx = re.compile(pat, re.M)
    return sum(len(rx.findall(p.read_text(errors="replace"))) for p in root.rglob(glob) if p.is_file())


def size(a: argparse.Namespace) -> None:
    up = Path(a.upstream)
    pyo, eps = up / "py-opendisplay", up / "epaper-dithering"
    py_src = scc(pyo / "src")
    rust_core = scc(eps / "packages" / "rust" / "core" / "src")
    binding = scc(eps / "packages" / "python" / "src")
    go_all = scc(REPO, ["--exclude-dir", "testdata,.venv,bench-results,.git"])
    norm = lambda p: p.lstrip("./")
    tool = lambda p: norm(p).startswith(("tools/", "internal/benchcase/")) or "prepare_bench_test" in p
    test = lambda p: p.endswith("_test.go")
    listing = subprocess.run(["go", "test", "-list", ".*", "./..."], cwd=REPO, capture_output=True, text=True)
    names = [ln for ln in listing.stdout.splitlines() if re.match(r"(Test|Benchmark|Fuzz|Example)", ln)]
    dump("size.json", {
        "scc_version": sh(["scc", "--version"]).strip(),
        "py_opendisplay_src": {"all": slice_sum(py_src), "python": slice_sum(py_src, lang="Python")},
        "epaper_rust_core_src": {"all": slice_sum(rust_core), "rust": slice_sum(rust_core, lang="Rust")},
        "epaper_python_binding_src": {"all": slice_sum(binding),
                                      "rust": slice_sum(binding, lang="Rust"), "python": slice_sum(binding, lang="Python")},
        "go_repo": {
            "all_excluding_testdata_venv_results": slice_sum(go_all),
            "go_all": slice_sum(go_all, lang="Go"),
            "go_library_and_cli": slice_sum(go_all, lambda p: not test(p) and not tool(p), "Go"),
            "go_tests": slice_sum(go_all, lambda p: test(p) and not tool(p), "Go"),
            "go_bench_and_tools": slice_sum(go_all, tool, "Go"),
        },
        "tests": {
            "py_opendisplay_def_test": count_defs(pyo / "tests", r"^\s*(?:async\s+)?def test_", "*.py"),
            "epaper_python_def_test": count_defs(eps / "packages" / "python" / "tests", r"^\s*(?:async\s+)?def test_", "*.py"),
            "epaper_rust_attr_test": count_defs(eps / "packages" / "rust" / "core", r"#\[test\]", "*.rs"),
            "go_test_funcs": sum(n.startswith("Test") for n in names),
            "go_benchmark_funcs": sum(n.startswith("Benchmark") for n in names),
            "go_list_ok": listing.returncode == 0,
        },
        "notes": "def test_ counts functions, not parametrized cases. go test -list counts top-level Test funcs, not subtests.",
    })


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = ap.add_subparsers(dest="cmd", required=True)
    sub.add_parser("startup").set_defaults(fn=startup)
    for name, fn in (("footprint", footprint), ("portability", portability)):
        p = sub.add_parser(name)
        p.add_argument("--foot-dir", required=True)
        p.set_defaults(fn=fn)
    p = sub.add_parser("size")
    p.add_argument("--upstream", required=True)
    p.set_defaults(fn=size)
    a = ap.parse_args()
    a.fn(a)


if __name__ == "__main__":
    main()

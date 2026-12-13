"""Parse a btmon HCI trace and write bench-results/btmon/radio.json.

Run from tools/oracle:  uv run ../bench/btmon_parse.py [trace.btsnoop]

Privacy: btmon text is read from a pipe and never saved. Packets that do not belong to the display
are dropped. Addresses and names are held in memory only and are never written or printed.
Advertisement packets are discarded as they are read.
"""

from __future__ import annotations

import json
import os
import re
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
SERIES = REPO / "bench-results" / "btmon" / "series"
OUT = REPO / "bench-results" / "btmon" / "radio.json"
SERVICE = "00002446"  # display GATT service UUID (0x2446), seen in the btmon text
HDR = re.compile(r"^[<>@=] .*?(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{6})\s*$")
KV = re.compile(r"^\s+((?:Min |Max )?(?:[Cc]onnection )?(?:[Ii]nterval|[Ll]atency)|Supervision timeout|Max (?:TX|RX) (?:octets|time)): ([\d.]+)")


def packets(path: str):
    """Yield (direction, timestamp, lines) for each btmon packet. Adverts are dropped here."""
    p = subprocess.Popen(["btmon", "-r", path, "-T", "-P", "-C", "300"], stdout=subprocess.PIPE, text=True)
    cur = None
    for ln in p.stdout:
        m = HDR.match(ln)
        if m or ln[:1] in "<>@=":
            if cur and not any("Advertising Report" in x for x in cur[2][1:3]):
                yield cur
            cur = None
            if m:
                ts = datetime.fromisoformat(m.group(1)).astimezone().timestamp()  # btmon prints local time
                cur = (ln[0], ts, [ln.rstrip()])
        elif cur:
            cur[2].append(ln.rstrip())
    if cur and not any("Advertising Report" in x for x in cur[2][1:3]):
        yield cur


def att(lines):
    """Return (op, handle_text, n, hex) for an ATT packet, or None."""
    if len(lines) < 2 or "ATT:" not in lines[1]:
        return None
    op = re.sub(r" \(0x..\).*", "", lines[1].split("ATT:")[1].strip())
    h = n = hx = None
    for x in lines[2:]:
        if x.strip().startswith("Handle:") and h is None:
            h = x.strip()
        m = re.match(r"\s+Data\[(\d+)\]: ([0-9a-f]*)", x)
        if m:
            n, hx = int(m.group(1)), m.group(2)
    return op, h, n, hx


def mine(ls, cur) -> bool:
    """True when the packet carries the display connection handle (header for ACL, body for events)."""
    m = re.search(r"Handle:? (\d+)", ls[0] if "ACL Data" in ls[0] else "\n".join(ls))
    return m is None or int(m.group(1)) == cur["handle"]


def parse(path: str) -> list[dict]:
    conns, cur = [], None
    for d, ts, ls in packets(path):
        head, body = ls[0], "\n".join(ls)
        if d == "<" and "(0x08|0x0043) plen" in head or d == "<" and "(0x08|0x000d) plen" in head:
            if cur:
                conns.append(cur)
            peer = re.search(r"Peer address: (\S+)", body)
            cur = dict(t_create=ts, peer=peer.group(1) if peer else None, ok=False, att=[], params=[],
                       display=False, dl=None, phy=None, mtu={})
            continue
        if cur is None:
            continue
        if "Connection Complete (0x" in body and d == ">":
            st = re.search(r"Status: (.*?) \(0x(..)\)", body)
            cur["t_complete"], cur["ok"] = ts, bool(st and st.group(2) == "00")
            cur["handle"] = int(re.search(r"Handle: (\d+)", body).group(1))
            cur["params"].append(("complete", dict(KV.match(x).groups() for x in ls if KV.match(x))))
            if not cur["ok"]:
                conns.append(cur)
                cur = None
        elif "t_complete" in cur and not mine(ls, cur):
            continue  # another connection on the adapter (not the display)
        elif "Connection Update Complete (0x" in body or "Connection Parameter Request (0x" in body:
            cur["params"].append(("update", dict(KV.match(x).groups() for x in ls if KV.match(x))))
        elif "LE Data Length Change" in body:
            cur["dl"] = dict(KV.match(x).groups() for x in ls if KV.match(x))
        elif "LE PHY Update Complete" in body:
            cur["phy"] = dict(re.findall(r"(TX|RX) PHY: (.*?) \(", body))
        elif d == "<" and "(0x01|0x0006) plen" in head:
            cur["t_disc_cmd"] = ts
        elif d == ">" and "Disconnec" in head and "(0x05) plen" in head:
            cur["t_disc"] = ts
            conns.append(cur)
            cur = None
        else:
            a = att(ls)
            if a and "t_complete" in cur:
                if SERVICE in body:
                    cur["display"] = True
                op, h, n, hx = a
                if op.startswith("Exchange MTU"):
                    cur["mtu"][op.split()[-1]] = int(re.search(r"RX MTU: (\d+)", body).group(1))
                elif op in ("Write Command", "Write Request", "Handle Value Notification"):
                    cur["att"].append((ts, "N" if op.startswith("Handle") else "W", op.endswith("Command"),
                                       SERVICE in (h or ""), n or 0, (hx or "")[:4]))
    if cur:
        conns.append(cur)
    return conns


def ms(a, b):
    return None if a is None or b is None else round((b - a) * 1000, 3)


def summarize(c: dict, label: str) -> dict:
    t0 = c["t_complete"]
    ev = c["att"]
    app = [e for e in ev if e[3]]
    w80 = [e[0] for e in app if e[1] == "W" and e[5] == "0080"]
    w81 = [e[0] for e in app if e[1] == "W" and e[5] == "0081"]
    w82 = [e[0] for e in app if e[1] == "W" and e[5] == "0082"]
    n73 = [e[0] for e in app if e[1] == "N" and e[5] == "0073"]
    a, b = (w80[0], w81[-1]) if w80 and w81 else (None, None)

    def stage(op):  # first client write to last notification of the same opcode
        w = [e[0] for e in app if e[1] == "W" and e[5] == op]
        n = [e[0] for e in app if e[1] == "N" and e[5] == op]
        return ms(w[0], n[-1]) if w and n else None

    ph = {k: {"writes": 0, "write_bytes": 0, "notifies": 0, "notify_bytes": 0} for k in ("before", "during", "after")}
    for ts, kind, _, _, n, _ in ev:
        k = "before" if a is None or ts < a else "during" if ts <= b else "after"
        ph[k]["writes" if kind == "W" else "notifies"] += 1
        ph[k]["write_bytes" if kind == "W" else "notify_bytes"] += n
    first_w = next((e[0] for e in ev if e[1] == "W"), None)
    first_app = app[0][0] if app else None
    last_w = [e[0] for e in app if e[1] == "W" and (not n73 or e[0] < n73[0])]
    mtu = c["mtu"]
    return dict(
        label=label, address="display", t_create_utc=datetime.fromtimestamp(c["t_create"], timezone.utc).isoformat(timespec="milliseconds"),
        setup_ms=dict(create_to_complete=ms(c["t_create"], t0), complete_to_first_att_write=ms(t0, first_w),
                      complete_to_first_app_write=ms(t0, first_app), create_to_first_app_write=ms(c["t_create"], first_app)),
        conn_params=[dict(source=s, **v) for s, v in c["params"]],
        phy=c["phy"], mtu=dict(client=mtu.get("Request"), server=mtu.get("Response"),
                               effective=min(mtu.values()) if len(mtu) == 2 else None),
        data_length=c["dl"], phases=ph,
        stage_ms=dict(fw_version=stage("0043"), auth=stage("0050"), config_read=stage("0040"),
                      air_transfer=ms(a, b), air_transfer_to_end_write=ms(a, w82[-1] if w82 else None),
                      refresh_wait=ms(last_w[-1] if last_w else None, n73[0] if n73 else None),
                      disconnect=ms(c.get("t_disc_cmd"), c.get("t_disc"))),
        connection_events="not in trace")


def runs() -> list[dict]:
    rows = [json.loads(x) for x in (SERIES / "index.jsonl").read_text().splitlines() if x.strip()]
    idx = [r for r in rows if r["kind"] == "lib"]
    lib = {k: [json.loads(x) for x in (SERIES / f"lib_{k}.jsonl").read_text().splitlines() if x.strip()] for k in ("go", "py")}
    seen, out = {"go": 0, "py": 0}, []
    for r in idx:  # the nth index row of an impl is run n of its lib file
        i = r["impl"]
        h = lib[i][seen[i]]
        seen[i] += 1
        t = datetime.fromisoformat(r["start"].replace("Z", "+00:00")).timestamp()
        out.append(dict(impl=i, round=r["round"], start=t, end=t + r["wall_s"] + 2, host=h))
    return out


HOST = {"connect": "connect", "fw_version": "fw_version", "auth": "auth", "config_read": "config_read",
        "transfer": "transfer", "refresh_wait": "refresh_wait", "disconnect": "disconnect"}


def main() -> None:
    path = sys.argv[1] if len(sys.argv) > 1 else os.path.expanduser("~/od-trace.btsnoop")
    conns = parse(path)
    disp = {c["peer"] for c in conns if c["display"] and c["peer"]}
    mine = [c for c in conns if c["display"] or (c["peer"] in disp)]
    rs, res = runs(), []
    for i, c in enumerate(mine, 1):
        label = f"connection {i}"
        if not c["ok"]:
            d = dict(label=label, address="display", failed=True,
                     t_create_utc=datetime.fromtimestamp(c["t_create"], timezone.utc).isoformat(timespec="milliseconds"))
        else:
            d = summarize(c, label)
        r = next((r for r in rs if r["start"] <= c["t_create"] <= r["end"]), None)
        if r:
            h = r["host"]
            d["run"] = dict(impl=r["impl"], round=r["round"], host_error=h.get("error"))
            if "error" not in h and not d.get("failed"):
                s = d["setup_ms"]["create_to_first_app_write"]
                sm = d["stage_ms"]
                pairs = {"connect": (h["connect"], s), "fw_version": (h["fw_version"], sm["fw_version"]),
                         "auth": (h["auth"], sm["auth"]), "config_read": (h["config_read"], sm["config_read"]),
                         "transfer": (h["transfer"], sm["air_transfer"]),
                         "transfer_vs_end_write": (h["transfer"], sm["air_transfer_to_end_write"]),
                         "refresh_wait": (h["refresh_wait"], sm["refresh_wait"]),
                         "disconnect": (h["disconnect"], sm["disconnect"])}
                d["host_ms"] = {k: v[0] for k, v in pairs.items()}
                d["gap_ms"] = {k: None if v[1] is None else round(v[0] - v[1], 3) for k, v in pairs.items()}
        res.append(d)
    doc = dict(source="btmon HCI trace, adapter hci0. HCI timestamps are host-side, taken at the kernel.",
               address="display", display_connections=len(mine),
               dropped_other_connections=len(conns) - len(mine), connections=res)
    OUT.write_text(json.dumps(doc, indent=1) + "\n")
    print(f"wrote {OUT.relative_to(REPO)}: {len(mine)} display connections, {len(conns) - len(mine)} other dropped")


if __name__ == "__main__":
    main()

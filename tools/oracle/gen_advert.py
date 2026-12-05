"""Generate golden files for the Go advert and payload packages.

Run from this directory: uv run gen_advert.py
Writes advert/testdata/advert_golden.json and payload/testdata/payload_golden.json.
"""

from __future__ import annotations

import json
import random
from pathlib import Path

from opendisplay.battery import voltage_to_percent
from opendisplay.models.advertisement import decode_sht40, parse_advertisement
from opendisplay.models.buzzer_activate import (
    BuzzerActivateConfig,
    hz_to_index,
    ms_to_units,
    note_to_index,
)
from opendisplay.models.led_flash import LedFlashConfig, LedFlashStep
from opendisplay.protocol.responses import parse_firmware_version, parse_read_ident

ROOT = Path(__file__).resolve().parents[2]
rng = random.Random(2446)

LEGACY_PREFIX = bytes([0x02, 0x36, 0x00, 0x6C, 0x00, 0xC3, 0x01])


def sht(r):
    if r is None:
        return None
    return {"start_byte": r.start_byte, "temperature_c": r.temperature_c, "humidity_percent": r.humidity_percent}


def advert_case(data: bytes) -> dict:
    out: dict = {"input": data.hex()}
    try:
        a = parse_advertisement(data)
    except ValueError:
        out["error"] = True
        return out
    touches = {}
    for s in range(-1, 9):
        t = a.touch_event(s)
        touches[str(s)] = None if t is None else {
            "contact_count": t.contact_count, "track_id": t.track_id, "x": t.x, "y": t.y,
            "event_type": t.event_type, "is_touching": t.is_touching,
        }
    out["result"] = {
        "battery_mv": a.battery_mv,
        "temperature_c": a.temperature_c,
        "loop_counter": a.loop_counter,
        "format_version": a.format_version,
        "reboot_flag": a.reboot_flag,
        "connection_requested": a.connection_requested,
        "session_required": a.session_required,
        "claim_mode": a.claim_mode,
        "awaiting_claim": a.awaiting_claim,
        "unconfigured": a.unconfigured,
        "dynamic_data": a.dynamic_data.hex(),
        "raw_data": a.raw_data.hex(),
        "button_events": [[e.raw, e.button_id, e.press_count, e.pressed] for e in a.button_events],
        "touch": touches,
        "sht40": {str(s): sht(a.sht40_reading(s)) for s in range(-1, 10)},
    }
    return out


def advert_inputs() -> list[bytes]:
    legacy = LEGACY_PREFIX + bytes([0x55, 0x0F, 0x16, 0x4D])
    v1 = bytes(range(1, 12)) + bytes([0x7C, 0x8B, 0x53])
    cases = [
        legacy,
        LEGACY_PREFIX + bytes([0x68, 0x10, 0x19, 0x64]),
        LEGACY_PREFIX + bytes([0xF0, 0x0A, 0x14, 0x32]),
        LEGACY_PREFIX + bytes([0xB8, 0x0B, 0xFB, 0x0A]),
        LEGACY_PREFIX + bytes([0x55, 0x0F, 0x16, 0xFF]),
        LEGACY_PREFIX + bytes([0x6E, 0x0F, 0x16, 0x01]),
        bytes([0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF, 0x00, 0x55, 0x0F, 0x16, 0x4D]),
        LEGACY_PREFIX[:5],
        b"",
        v1,
        b"\x46\x24" + legacy,
        b"\x46\x24" + v1,
        b"\x24\x46" + v1,
        b"\x46\x24" + v1 + b"\x00",
        bytes.fromhex("ffffffffffffffffffffff860016"),
        bytes.fromhex("4624ffffffffffffffffffffff860016"),
        bytes(11) + bytes([0x7C, 0x8B, 0x0C]),
        bytes([0x0A]) + bytes(10) + bytes([0x7C, 0x8B, 0x08]),
        bytes([0x01, 100, 0, 200, 0]) + bytes(6) + bytes([0x7C, 0x8B, 0x00]),
        bytes(7) + bytes.fromhex("d7c109") + bytes(1) + bytes([0x7C, 0x8B, 0x00]),
        bytes.fromhex("d7c109") + bytes(8) + bytes([0x7C, 0x8B, 0x00]),
        bytes(8) + bytes.fromhex("d7c109") + bytes([0x7C, 0x8B, 0x00]),
        bytes(8) + b"\xff\xff\xff" + bytes([0x7C, 0x8B, 0x00]),
        bytes(11) + bytes([0xFF, 0xFF, 0xFF]),
        bytes(11) + bytes([0x00, 0x00, 0x00]),
    ]
    # Every length from 0 to 20, with and without the company ID prefix.
    for n in range(21):
        body = bytes((i * 37 + 5) & 0xFF for i in range(n))
        cases += [body, b"\x46\x24" + body, (LEGACY_PREFIX + body)[:n]]
    # Every status byte and every temperature byte.
    for b in range(256):
        cases.append(bytes([0x0A] + [0] * 10) + bytes([0x7C, 0x8B, b]))
        cases.append(bytes(11) + bytes([b, 0x8B, 0x01]))
        cases.append(LEGACY_PREFIX + bytes([b, 0x0F, b, b]))
    # Touch blocks at each offset with each contact count.
    for s in range(7):
        for cc in (0, 1, 5, 6, 7, 15):
            d = bytearray(11)
            d[s : s + 5] = bytes([cc | 0x30, 0x34, 0x12, 0xFE, 0xFF])
            cases.append(bytes(d) + bytes([0x7C, 0x8B, 0x00]))
    # Random payloads of many lengths.
    for _ in range(400):
        n = rng.choice([11, 13, 14, 15, 16, 17, 20, 31])
        body = bytes(rng.randrange(256) for _ in range(n))
        if rng.random() < 0.3:
            body = b"\x46\x24" + body[2:]
        if n in (11, 13) and rng.random() < 0.5:
            off = 2 if n == 13 else 0
            body = body[:off] + LEGACY_PREFIX + body[off + 7 :]
        cases.append(body)
    return cases


def sht_inputs() -> list[dict]:
    raws = [b"\xff\xff\xff", b"\x00\x00\x00", bytes.fromhex("d7c109"), b"\x01\x02", b"", b"\x01\x02\x03\x04"]
    for packed in (1, 0x3E8, 0x3E9, (1650 << 10) | 1000, (1651 << 10), (400 << 10), 0x7FFFFF, 0x800000, 0x1FFFFF):
        raws.append(packed.to_bytes(3, "little"))
    raws += [bytes(rng.randrange(256) for _ in range(3)) for _ in range(500)]
    out = []
    for r in raws:
        try:
            out.append({"input": r.hex(), "result": sht(decode_sht40(r, 4))})
        except ValueError:
            out.append({"input": r.hex(), "error": True})
    return out


def battery_cases() -> list[dict]:
    out = []
    for chem in range(0, 7):
        for mv in list(range(2000, 4700, 7)) + [-1, 0, 3000, 4200, 65535]:
            out.append({"mv": mv, "chemistry": chem, "result": voltage_to_percent(mv, chem)})
    return out


def led_step(d):
    return LedFlashStep(*d)


def led_cases() -> dict:
    build = []
    specs = [
        dict(mode=1, brightness=8, steps=[[0, 0, 0, 0]] * 3, group_repeats=1, reserved=0),
        dict(mode=1, brightness=16, steps=[[0xE0, 2, 2, 5], [0x1C, 3, 4, 7], [0x03, 1, 6, 9]], group_repeats=3, reserved=0),
        dict(mode=1, brightness=8, steps=[[0, 0, 0, 0]] * 3, group_repeats=None, reserved=0),
        dict(mode=1, brightness=0, steps=[[0, 0, 0, 0]] * 3, group_repeats=1, reserved=0),
        dict(mode=1, brightness=17, steps=[[0, 0, 0, 0]] * 3, group_repeats=1, reserved=0),
        dict(mode=1, brightness=8, steps=[[0, 0, 0, 0]] * 3, group_repeats=0, reserved=0),
        dict(mode=1, brightness=8, steps=[[0, 0, 0, 0]] * 3, group_repeats=254, reserved=0),
        dict(mode=1, brightness=8, steps=[[0, 0, 0, 0]] * 3, group_repeats=255, reserved=0),
        dict(mode=16, brightness=8, steps=[[0, 0, 0, 0]] * 3, group_repeats=1, reserved=0),
        dict(mode=-1, brightness=8, steps=[[0, 0, 0, 0]] * 3, group_repeats=1, reserved=0),
        dict(mode=1, brightness=8, steps=[[256, 0, 0, 0]] + [[0, 0, 0, 0]] * 2, group_repeats=1, reserved=0),
        dict(mode=1, brightness=8, steps=[[0, 16, 0, 0]] + [[0, 0, 0, 0]] * 2, group_repeats=1, reserved=0),
        dict(mode=1, brightness=8, steps=[[0, 0, 16, 0]] + [[0, 0, 0, 0]] * 2, group_repeats=1, reserved=0),
        dict(mode=1, brightness=8, steps=[[0, 0, 0, -1]] + [[0, 0, 0, 0]] * 2, group_repeats=1, reserved=0),
        dict(mode=1, brightness=8, steps=[[0, 0, 0, 0]] * 3, group_repeats=1, reserved=256),
    ]
    for _ in range(200):
        specs.append(dict(
            mode=rng.randrange(-1, 17), brightness=rng.randrange(0, 18),
            steps=[[rng.randrange(0, 257), rng.randrange(0, 17), rng.randrange(0, 17), rng.randrange(-1, 257)] for _ in range(3)],
            group_repeats=rng.choice([None, 0, 1, 2, 100, 253, 254, 255, rng.randrange(1, 255)]),
            reserved=rng.choice([0, 0, 255, 256, rng.randrange(256)]),
        ))
    for s in specs:
        case = dict(s)
        try:
            cfg = LedFlashConfig(
                mode=s["mode"], brightness=s["brightness"],
                step1=led_step(s["steps"][0]), step2=led_step(s["steps"][1]), step3=led_step(s["steps"][2]),
                group_repeats=s["group_repeats"], reserved=s["reserved"],
            )
            case["bytes"] = cfg.to_bytes().hex()
        except ValueError:
            case["error"] = True
        build.append(case)
    parse = []
    raws = [bytes([0x70, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xFF, 0]), bytes(11), bytes(13), b""]
    raws += [bytes(rng.randrange(256) for _ in range(12)) for _ in range(200)]
    for r in raws:
        case = {"input": r.hex()}
        try:
            c = LedFlashConfig.from_bytes(r)
            case["result"] = {
                "mode": c.mode, "brightness": c.brightness, "group_repeats": c.group_repeats, "reserved": c.reserved,
                "steps": [[st.color, st.flash_count, st.loop_delay_units, st.inter_delay_units] for st in (c.step1, c.step2, c.step3)],
            }
        except ValueError:
            case["error"] = True
        parse.append(case)
    return {"build": build, "parse": parse}


def try_val(fn):
    try:
        return {"result": fn()}
    except ValueError:
        return {"error": True}


def buzzer_cases() -> dict:
    hz = [{"hz": h, "result": hz_to_index(h)} for h in list(range(-5, 25001)) + [99999, 1000000]]
    ms = [{"ms": m, "result": ms_to_units(m)} for m in list(range(-10, 1400)) + [99999]]
    notes_in = ["A4", "C5", "A5", "G5", "G8", "C0", "B5", "C#5", "Cs5", "cs5", "CS5", "Bb4", "A#4", "As4",
                "A4+", "A4p", "A4P", "As4p", "a4", "REST", "rest", "r", "R", "Rest", "A-1", "B10", "A11", "H4",
                "", "xyz", "A", "4", "A#", "A4x", "##4", " A4 ", "BB4", "Bs10", "Cb-1", "C-1", "C-1+", "E10",
                "E10+", "F10", "A04", "A-0", "A+4", "A4++", "Ab-1", "Bb-1", "1", "-1", "Z9", "C#-1p", "Gb10",
                "D#10p", "a#4P", "\tB3\n", "R4", "RE", "C99999999999999999999"]
    for _ in range(300):
        name = rng.choice("ABCDEFGHrR") + rng.choice(["", "#", "s", "b", "S", "B", "x"]) + str(rng.randrange(-2, 12)) + rng.choice(["", "", "+", "p", "q"])
        notes_in.append(name)
    notes = [{"name": n, **try_val(lambda n=n: note_to_index(n))} for n in notes_in]
    melodies_in = [
        ("A4:200 R:50 144:200", {}),
        ("C5/4 C5/4 G5/4 G5/4 A5/4 A5/4 G5/2", {"tempo": 120}),
        ("C5 C5 G5 G5 A5 A5 G5/2", {"tempo": 120, "default_length": 4}),
        ("A4:200", {}), ("A4/4", {"tempo": 120}), ("A4/4.", {"tempo": 120}), ("C5/8t", {"tempo": 120}),
        ("A4/4", {"tempo": 60}), ("A4:200 C5/4 R:50", {"tempo": 120}), ("A4", {"default_ms": 200}),
        ("A4", {"tempo": 120, "default_ms": 200, "default_length": 4}),
        ("A4:50", {"tempo": 120, "default_ms": 200, "default_length": 4}),
        ("0:50 144:200", {}), ("A4:200, R:50, 144:200", {}), ("A4:200", {"repeats": 3}),
        ("A4:200 C5:200", {}), ("", {}), ("   ", {}), ("A4:200 | C5:200", {}), ("A4:2000", {}),
        ("A4:1275", {}), ("A4:1276", {}), ("A4:0", {}), ("A4:", {}), (":200", {}), ("/4", {}),
        ("A4/3", {}), ("A4/4.t", {}), ("A4/4..", {}), ("A4/4tt", {}), ("A4/1", {"tempo": 120}),
        ("A4/1", {"tempo": 240}), ("A4/1", {"tempo": 188}), ("A4/32t", {"tempo": 300}), ("A4/16.", {"tempo": 97}),
        ("256:10", {}), ("255:10", {}), ("12a:10", {}), ("A4:2:3", {}), ("A4/4:20", {}), ("A4:-5", {}),
        ("A4", {"tempo": 0}), ("A4", {"tempo": -1}), ("A4", {"repeats": 0}), ("A4", {"repeats": 255}),
        ("A4", {"repeats": 256}), ("A4", {"default_length": 3}), ("A4", {"default_length": 0}),
        ("A4", {"default_ms": 1276}), ("A4", {"default_ms": -50}), ("A4", {"default_ms": 0}),
        ("A4", {"default_length": 1, "tempo": 30}), ("A4", {"default_length": 1, "tempo": 189}),
        ("A4,,C5\t\nG5", {}), (",A4,", {}), ("rest:10 REST/8 r", {}), ("H4:10", {}), ("A4:10 X", {}),
        (" ".join(["A4:10"] * 120), {}), (" ".join(["A4:10"] * 121), {}), ("A4:007", {}),
        ("A4:2.5", {}), ("A4:12 B4:13 C5:17 D5:3 E5:2 F5:7 G5:8", {}),
    ]
    for _ in range(150):
        toks = []
        for _ in range(rng.randrange(1, 8)):
            item = rng.choice(["A4", "C#5", "Bb3", "R", "0", "144", "G5p", "E10", str(rng.randrange(300))])
            dur = rng.choice(["", ":" + str(rng.randrange(0, 1400)), "/" + str(rng.choice([1, 2, 4, 8, 16, 32, 3])) + rng.choice(["", ".", "t"])])
            toks.append(item + dur)
        opts = {}
        if rng.random() < 0.5:
            opts["tempo"] = rng.randrange(20, 400)
        if rng.random() < 0.3:
            opts["default_length"] = rng.choice([1, 2, 4, 8, 16, 32])
        if rng.random() < 0.3:
            opts["default_ms"] = rng.randrange(1, 1300)
        if rng.random() < 0.3:
            opts["repeats"] = rng.randrange(1, 256)
        melodies_in.append((" ".join(toks), opts))
    melodies = [
        {"notes": n, "opts": o, **try_val(lambda n=n, o=o: BuzzerActivateConfig.melody(n, **o).to_bytes().hex())}
        for n, o in melodies_in
    ]
    singles = []
    for h, m, r in [(440, 200, 1), (0, 0, 0), (4000, 1275, 255), (12000, 5, -3), (1, 99999, 2), (440, 200, 256)]:
        try:
            singles.append({"hz": h, "ms": m, "repeats": r,
                            "result": BuzzerActivateConfig.single_tone(frequency_hz=h, duration_ms=m, repeats=r).to_bytes().hex()})
        except ValueError:
            singles.append({"hz": h, "ms": m, "repeats": r, "error": True})
    return {"hz": hz, "ms": ms, "notes": notes, "melodies": melodies, "single_tone": singles}


def fw_cases() -> list[dict]:
    raws = [
        bytes([0x00, 0x43, 2, 27, 7]) + b"abc1234",
        bytes([0x00, 0x43, 2, 27, 7]) + b"abc1234" + bytes([1]),
        bytes([0x80, 0x43, 3, 0, 2]) + b"ff" + bytes([9, 9]),
        bytes([0x00, 0x44, 2, 27, 1]) + b"a",
        bytes([0x00, 0x43, 2, 27, 0]),
        bytes([0x00, 0x43, 2, 27, 5]) + b"ab",
        bytes([0x00, 0x43, 2, 27, 2]) + b"\xffa",
        bytes([0x00, 0x43, 2, 27]),
        b"",
        bytes([0x00, 0x43, 255, 255, 1]) + b"\x7f" + bytes([255]),
    ]
    out = []
    for r in raws:
        try:
            out.append({"input": r.hex(), "result": dict(parse_firmware_version(r))})
        except Exception:  # InvalidResponseError
            out.append({"input": r.hex(), "error": True})
    return out


def ident_cases() -> list[dict]:
    rec = bytes([0x34, 0x12, 0x20, 0x03, 0xE0, 0x01, 0x05])
    tail = bytes([0x3F, 0x00, 0x10, 0x40, 0x00, 0x03])
    raws = [
        bytes([0x00, 0x46, 2, 1, 0]),
        bytes([0x00, 0x46, 2, 1, 1]) + rec,
        bytes([0x80, 0x46, 3, 5, 2]) + rec + rec + tail,
        bytes([0x00, 0x46, 3, 9, 1]) + rec + tail + b"\xaa\xbb",
        bytes([0x00, 0x46, 3, 6, 1]) + rec + tail[:3],
        bytes([0x00, 0x46, 3, 1, 2]) + rec,
        bytes([0x00, 0x47, 3, 1, 0]),
        bytes([0x00, 0x46, 3, 1]),
        b"",
    ]
    out = []
    for r in raws:
        try:
            d = parse_read_ident(r)
            out.append({"input": r.hex(), "result": {
                "proto_minor": d.proto_minor, "fw_target": int(d.fw_target),
                "displays": [[x.panel_ic_type, x.pixel_width, x.pixel_height, x.color_scheme] for x in d.displays],
                "flags": d.flags, "max_config": d.max_config, "max_seq_steps": d.max_seq_steps,
                "escapes": d.escapes, "extra": d.extra.hex(),
            }})
        except Exception:  # InvalidResponseError
            out.append({"input": r.hex(), "error": True})
    return out


def write(rel: str, obj) -> None:
    path = ROOT / rel
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(obj, separators=(",", ":")) + "\n")


if __name__ == "__main__":
    write("advert/testdata/advert_golden.json", {
        "adverts": [advert_case(d) for d in advert_inputs()],
        "sht40": sht_inputs(),
        "battery": battery_cases(),
    })
    write("payload/testdata/payload_golden.json", {
        "led": led_cases(),
        "buzzer": buzzer_cases(),
        "firmware_version": fw_cases(),
        "ident": ident_cases(),
    })

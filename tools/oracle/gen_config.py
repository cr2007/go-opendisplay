"""Generate golden files for the Go config package (config/testdata).

Run from this directory: uv run gen_config.py

Each case writes some of these files under config/testdata/:
  <name>.input.bin           raw CONFIG_READ bytes (wrapper + packets + CRC)
  <name>.serialized.bin      serialize_config(parse(input))
  <name>.export.json         json.dumps(config_to_json(parse(input)), indent=2)
  <name>.json_roundtrip.bin  serialize_config(config_from_json(export))
  <name>.import.json         a hand-written Config Builder JSON (import cases)
  <name>.import.bin          serialize_config(config_from_json(import.json))
cases.json lists every case and its expected errors.
drive_views.json holds the drive views (modes, LUTs, calibrations, panels, raw packets) of two cases and of one set of packets with a different byte in every field.

All encryption keys are fake (00..0f or zero).
"""

from __future__ import annotations

import json
from pathlib import Path

from opendisplay.models import config_from_json, config_to_json
from opendisplay.models.config import (
    BinaryInputs,
    DataBus,
    DataExtended,
    DisplayConfig,
    FlashConfig,
    GlobalConfig,
    LedConfig,
    ManufacturerData,
    NfcConfig,
    PassiveBuzzer,
    PowerOption,
    SecurityConfig,
    SensorData,
    SystemConfig,
    TouchController,
    WifiConfig,
)
from opendisplay.models.panel_drive import LengthPrefixedPacket
from opendisplay.protocol.config_parser import parse_config_response
from opendisplay.protocol.config_serializer import calculate_config_crc, serialize_config

OUT = Path(__file__).resolve().parents[2] / "config" / "testdata"
# Copied from py-opendisplay tests/fixtures/configs (its key is zeroed upstream).
FIXTURE = OUT / "src" / "bg22_alpha_drive_packets.bin"
# An export of py-opendisplay 8.2.0: the setting names from before 8.3.0.
OLD_NAMES = OUT / "src" / "old_names.json"
# Files of this folder that this script does not write.
KEEP = ("README.md", "json_fields.golden")
EXPORTED_AT = "2026-01-01T00:00:00.000Z"
FAKE_KEY = bytes(range(16))


def wrap(packets: bytes, version: int = 1) -> bytes:
    body = b"\x00\x00" + bytes([version]) + packets
    return body + calculate_config_crc(body).to_bytes(2, "little")


def export_text(cfg: GlobalConfig) -> str:
    data = config_to_json(cfg)
    data["exported_at"] = EXPORTED_AT
    return json.dumps(data, indent=2)


def system(**kw) -> SystemConfig:
    base = dict(ic_type=1, communication_modes=1, device_flags=0, pwr_pin=0xFF, reserved=bytes(15))
    base.update(kw)
    return SystemConfig(**base)


def manufacturer(**kw) -> ManufacturerData:
    base = dict(manufacturer_id=1, board_type=5, board_revision=2, reserved=bytes(5))
    base.update(kw)
    return ManufacturerData(**base)


def power(**kw) -> PowerOption:
    base = dict(
        power_mode=1,
        battery_capacity_mah=(1200).to_bytes(3, "little"),
        sleep_timeout_ms=1000,
        tx_power=8,
        sleep_flags=0,
        battery_sense_pin=0xFF,
        battery_sense_enable_pin=0xFF,
        battery_sense_flags=0,
        capacity_estimator=1,
        voltage_scaling_factor=100,
        deep_sleep_current_ua=5,
        deep_sleep_time_seconds=600,
        charge_enable_pin=0xFF,
        charge_state_pin=0xFF,
        charger_flags=0,
        min_wake_time_seconds=120,
        screen_timeout_seconds=10,
        reserved=bytes(4),
    )
    base.update(kw)
    return PowerOption(**base)


def display(i: int = 0, **kw) -> DisplayConfig:
    base = dict(
        instance_number=i,
        display_technology=1,
        panel_ic_type=39,
        pixel_width=800,
        pixel_height=480,
        active_width_mm=163,
        active_height_mm=98,
        tag_type=0,
        rotation=0,
        reset_pin=3,
        busy_pin=4,
        dc_pin=5,
        cs_pin=6,
        data_pin=7,
        partial_update_support=1,
        color_scheme=0,
        transmission_modes=0x13,
        clk_pin=8,
        reserved_pins=b"\xff" * 7,
        full_update_mC=250,
        reserved=bytes(4),
    )
    base.update(kw)
    return DisplayConfig(**base)


def base_config(**kw) -> GlobalConfig:
    base = dict(system=system(), manufacturer=manufacturer(), power=power(), displays=[display()], version=1)
    base.update(kw)
    return GlobalConfig(**base)


def full_config() -> GlobalConfig:
    return base_config(
        displays=[display(0, color_scheme=3, rotation=1), display(1, panel_ic_type=29, color_scheme=1)],
        leds=[
            LedConfig(0, 0, 10, 11, 12, 0xFF, 0x10, bytes(15)),
            LedConfig(1, 1, 13, 0xFF, 0xFF, 0xFF, 0x01, bytes(15)),
        ],
        sensors=[
            SensorData(0, 4, 0, 0x44, 0, bytes(24)),
            SensorData(1, 5, 0, 0x55, 3, bytes(24)),
            SensorData(2, 6, 1, 0x6B, 0xFF, bytes(24)),
        ],
        data_buses=[DataBus(0, 1, 20, 21, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 400000, 0x01, 0x03, 0, bytes(14))],
        binary_inputs=[
            BinaryInputs(0, 1, 0, bytes([30, 31, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF]), 0x01, 0x03, 0x03, 0, 2, 1, 3),
            BinaryInputs.adc_ladder(
                instance_number=1, adc_pin=2, id_base=1, button_data_byte_index=4, thresholds=[3000, 2000, 1000, 0]
            ),
        ],
        wifi_config=WifiConfig.from_strings(
            ssid="TestNet", password="hunter22", encryption_type=3, server_url="srv.example", server_port=2446
        ),
        security_config=SecurityConfig(1, FAKE_KEY, 300, 0x05, 9, bytes(43)),
        touch_controllers=[TouchController(0, 1, 0, 0x5D, 15, 16, 0, 0x05, 25, 2, bytes([7]) + bytes(20))],
        buzzers=[PassiveBuzzer(0, 17, 0xFF, 0x01, 50, bytes(27))],
        nfc_configs=[NfcConfig(0, 1, 0, 1, 22, 2, 1, 10, 23, 1, 5, 6, 7, 3, 0, 0, bytes(16))],
        flash_configs=[FlashConfig(0, 0, 0, 1, 24, 25, 26, 0xFF, 0, 0, 0, 0, bytes([27, 28, 0xFF]) + bytes(17))],
        data_extended=DataExtended.from_strings(
            manufacturer_name="ACME",
            model_name="Model X",
            serial_number="SN-0001",
            friendly_name="Kitchen",
            device_location="Wall",
            device_id="id-42",
            custom_string_1="c1",
            custom_string_2="",
            custom_string_3="c3",
        ),
    )


def edge_config() -> GlobalConfig:
    ff15 = bytes(range(1, 16))
    return base_config(
        system=SystemConfig(0xFFFF, 0xFF, 0xFF, 0xFF, ff15, 0, 0xFE),
        manufacturer=ManufacturerData(0xFFFF, 0xFF, 0xFF, b"\xaa" * 5, 0xFFFF, 0xFFFE, 0x1234, (1 << 48) - 1, firmware_flags=0xFD),
        power=power(
            power_mode=0xFF,
            battery_capacity_mah=b"\xff\xff\xff",
            sleep_timeout_ms=0xFFFF,
            tx_power=0xFF,
            deep_sleep_current_ua=0xFFFFFFFF,
            voltage_scaling_factor=0xFFFF,
            min_wake_time_seconds=0xFFFF,
            reserved=b"\x01\x02\x03\x04",
        ),
        displays=[
            display(
                0xFF,
                display_technology=0xFF,
                panel_ic_type=0xFFFF,
                pixel_width=0xFFFF,
                pixel_height=1,
                tag_type=0xABCD,
                rotation=7,
                color_scheme=200,
                transmission_modes=0xFF,
                reserved_pins=bytes([1, 2, 3, 4, 5, 6, 7]),
                full_update_mC=0xFFFF,
                frame_split=0x10,
                frame_scan=0x11,
                part_width=0x1312,
                part_stride=0x1514,
                plane_invert=0x16,
                pixel_pack=0x17,
                row_order=0x18,
                reserved=bytes(range(0x19, 0x1D)),
            )
        ],
        leds=[LedConfig(3, 0xFF, 0, 0, 0, 0, 0xFF, b"\x99" * 15)],
        sensors=[SensorData(3, 0xFFFF, 0xFF, 0xFF, 0xFF, b"\x77" * 24)],
        data_buses=[DataBus(3, 0xFF, 1, 2, 3, 4, 5, 6, 7, 0xFFFFFFFF, 0xFF, 0xFF, 0xFF, b"\x66" * 14)],
        binary_inputs=[BinaryInputs(3, 0xFF, 0xFF, b"\x01" * 8, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, b"\x55" * 12)],
        wifi_config=WifiConfig(
            ssid="café-☃-\U0001f600".encode(),
            password=b"p" * 32,
            encryption_type=0xFF,
            server_url=b"h" * 64,
            server_port=0x1234,
            reserved=b"\x01" * 29,
        ),
        security_config=SecurityConfig(0xFF, b"\xff" * 16, 0xFFFF, 0xFF, 0xFF, b"\x33" * 43),
        touch_controllers=[TouchController(3, 0xFFFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, b"\x22" * 21)],
        buzzers=[PassiveBuzzer(3, 0xFF, 0xFF, 0xFF, 0xFF, b"\x11" * 27)],
        nfc_configs=[NfcConfig(3, *([0xFF] * 15), b"\x44" * 16)],
        flash_configs=[FlashConfig(3, *([0xFF] * 11), b"\x88" * 20)],
        data_extended=DataExtended(
            manufacturer_name=b"M" * 32,
            model_name='quote " back \\ tab \t nl \n del \x7f'.encode(),
            serial_number="üñî".encode(),
            friendly_name=b"\xff\xfeabc",
            device_location=b"",
            device_id=b"x\x00garbage-after-nul",
            custom_string_1=b"<&>",
            custom_string_2=b"\x01\x1f",
            custom_string_3=b"",
        ),
        version=7,
    )


def lp(number: int, ptype: int, body: bytes) -> LengthPrefixedPacket:
    return LengthPrefixedPacket(number, ptype, body)


def drive_packets() -> list[LengthPrefixedPacket]:
    panel = bytes([0, 0x03, 1]) + (5000).to_bytes(2, "little") + (100).to_bytes(2, "little")
    panel += bytes([0, 1, 3, 2]) + bytes([2, 3]) + b"\x01\x02\x03"
    name = b"full".ljust(12, b"\x00")
    mode0 = bytes([0, 0]) + name + bytes([3, 1, (-10) & 0xFF, 50, 1]) + bytes([0xFF] * 8) + bytes(8)
    mode0 += (4).to_bytes(2, "little") + b"\xde\xad\xbe\xef"
    name1 = b"fast\xe9".ljust(12, b"\x00")
    mode1 = bytes([0, 1]) + name1 + bytes([0xFF, 2, 0, 40, 0]) + bytes([1, 2] + [0] * 6) + bytes([5, 6] + [0] * 6)
    mode1 += (0).to_bytes(2, "little")
    lut_data = bytes(range(20))
    crc = 0xFFFF
    for byte in lut_data:
        crc ^= byte << 8
        for _ in range(8):
            crc = ((crc << 1) ^ 0x1021) & 0xFFFF if crc & 0x8000 else (crc << 1) & 0xFFFF
    lut = bytes([0, 1]) + crc.to_bytes(2, "little") + lut_data
    bad_lut = bytes([0, 2]) + b"\x00\x00" + b"\x01"
    cal = bytes([0, 0, 1, 2]) + (0b01).to_bytes(2, "little") + (9000).to_bytes(2, "little", signed=True)
    cal += (-150).to_bytes(2, "little", signed=True) + (275).to_bytes(2, "little", signed=True)
    cal += (0b10).to_bytes(2, "little") + (1234).to_bytes(2, "little", signed=True)
    cal += (32767).to_bytes(2, "little", signed=True) + (-32768).to_bytes(2, "little", signed=True)
    short_mode = bytes([0, 9, 1])
    return [
        lp(10, 0xB1, panel),
        lp(11, 0xAE, mode0),
        lp(12, 0xAE, mode1),
        lp(13, 0xAF, lut),
        lp(14, 0xAF, bad_lut),
        lp(15, 0xB0, cal),
        lp(16, 0xB2, b"\x01\x02"),
        lp(17, 0xB3, b"\x07"),
        lp(18, 0xB3, b""),
        lp(19, 0x90, b"unknown-but-kept"),
        lp(20, 0xAE, short_mode),
    ]


def findmy(number: int) -> bytes:
    return bytes([number, 0x2D]) + bytes((i * 7) & 0xFF for i in range(128))


def packets_of(cfg: GlobalConfig) -> bytes:
    """The TLV packets of a config, without wrapper and CRC."""
    return serialize_config(cfg)[3:-2]


def hdr(number: int, ptype: int) -> bytes:
    return bytes([number, ptype])


def drive_views(cfg: GlobalConfig) -> dict:
    """What the drive views of the Go config package must return for cfg."""
    raw = lambda q: None if q is None else {"number": q.number, "body": q.body.hex()}  # noqa: E731
    return {
        "packets": [{"number": q.number, "type": q.packet_type, "body": q.body.hex()} for q in cfg.length_prefixed_packets],
        "modes": [
            {
                "instance": m.instance_number, "mode_index": m.mode_index, "name": m.name,
                "color_scheme": m.color_scheme, "passes": m.passes, "temp_min_c": m.temp_min_c,
                "temp_max_c": m.temp_max_c, "temp_policy": m.temp_policy, "lut_slots": list(m.lut_slots),
                "vsn1": list(m.vsn1), "sequence": m.sequence.hex(),
            }
            for m in cfg.display_modes
        ],
        "luts": [
            {"instance": x.instance_number, "slot": x.lut_slot, "crc16": x.crc16, "data": x.data.hex(), "crc_valid": x.crc_valid}
            for x in cfg.display_luts
        ],
        "calibrations": [
            {
                "instance": c.instance_number, "mode_index": c.mode_index, "flags": c.flags, "measured": c.measured,
                "entries": [{"codes": e.codes, "l": e.lab_l, "a": e.lab_a, "b": e.lab_b} for e in c.entries],
            }
            for c in cfg.display_calibrations
        ],
        "panels": [
            {
                "instance": q.instance_number, "flags": q.flags, "busy_idle_level": q.busy_idle_level,
                "busy_timeout_ms": q.busy_timeout_ms, "busy_fixed_delay_ms": q.busy_fixed_delay_ms,
                "code_map": list(q.code_map), "mode_count": q.mode_count, "sleep_sequence": q.sleep_sequence.hex(),
            }
            for q in cfg.display_panels
        ],
        "action_table": raw(cfg.action_table),
        "controllers": [raw(q) for q in cfg.display_controllers],
    }


def distinct_packets() -> list[LengthPrefixedPacket]:
    """Drive packets whose every field byte differs, so a wrong offset shows."""
    mode = bytes([0x11, 0x12]) + b"M1\x00" + bytes(range(0x41, 0x4A)) + bytes([0x15, 5, 0xF9, 0x36, 2])
    mode += bytes(range(0x21, 0x29)) + bytes(range(0x31, 0x39)) + (3).to_bytes(2, "little") + b"\xa1\xa2\xa3"
    lut = bytes([0x41, 0x42]) + (0x4443).to_bytes(2, "little") + b"\x51\x52\x53"
    cal = bytes([0x61, 0x62, 0x63, 2])
    for codes, lab in ((0x1234, (-1000, 2345, -3456)), (0xABCD, (321, -654, 987))):
        cal += codes.to_bytes(2, "little") + b"".join(v.to_bytes(2, "little", signed=True) for v in lab)
    panel = bytes([0x71, 0x72, 0x73]) + (0x7574).to_bytes(2, "little") + (0x7776).to_bytes(2, "little")
    panel += bytes([0x78, 0x79, 0x7A, 0x7B, 0x7C, 2]) + b"\xb1\xb2"
    return [
        lp(0x21, 0xAE, mode), lp(0x22, 0xAF, lut), lp(0x23, 0xB0, cal), lp(0x24, 0xB1, panel),
        lp(0x25, 0xB2, b"\xc1\xc2\xc3"), lp(0x26, 0xB2, b"\xc4"), lp(0x27, 0xB3, b"\xd1"), lp(0x28, 0xB3, b"\xd2\xd3"),
    ]


def main() -> None:
    for old in OUT.iterdir():
        if old.is_file() and old.name not in KEEP:
            old.unlink()
    cases: list[dict] = []
    views: dict[str, dict] = {}

    def add_bytes(name: str, raw: bytes, *, require_display: bool = True) -> None:
        entry: dict = {"name": name, "kind": "bytes", "require_display": require_display}
        (OUT / f"{name}.input.bin").write_bytes(raw)
        try:
            cfg = parse_config_response(raw, require_display=require_display)
        except Exception as err:  # noqa: BLE001
            entry["parse_error"] = str(err)
            cases.append(entry)
            return
        (OUT / f"{name}.serialized.bin").write_bytes(serialize_config(cfg))
        if name in ("drive_packets", "bg22_fixture"):
            views[name] = drive_views(cfg)
        text = export_text(cfg)
        (OUT / f"{name}.export.json").write_text(text)
        try:
            back = config_from_json(json.loads(text))
            (OUT / f"{name}.json_roundtrip.bin").write_bytes(serialize_config(back))
        except Exception as err:  # noqa: BLE001
            entry["import_error"] = str(err)
        cases.append(entry)

    def add_config(name: str, cfg: GlobalConfig) -> None:
        add_bytes(name, serialize_config(cfg))

    def add_import(name: str, data: object) -> None:
        entry: dict = {"name": name, "kind": "import"}
        (OUT / f"{name}.import.json").write_text(json.dumps(data, indent=2))
        try:
            cfg = config_from_json(data)  # type: ignore[arg-type]
            (OUT / f"{name}.import.bin").write_bytes(serialize_config(cfg))
        except Exception as err:  # noqa: BLE001
            entry["import_error"] = str(err)
        cases.append(entry)

    add_config("minimal", base_config())
    add_config("full", full_config())
    add_config("edge_values", edge_config())
    add_config("version_zero", base_config(version=0))
    add_config(
        "five_displays_truncated",
        base_config(displays=[display(i, pixel_width=100 + i) for i in range(5)]),
    )
    add_config("four_sensors", base_config(sensors=[SensorData(i, i + 1, 0, 0x40 + i, i, bytes(24)) for i in range(4)]))
    add_config("drive_packets", base_config(length_prefixed_packets=drive_packets()))
    add_config("findmy", base_config(findmy_config_raw=findmy(30)))
    add_config("findmy_twice", base_config(findmy_config_raw=findmy(30) + findmy(31)))
    add_config(
        "unknown_tail",
        base_config(unparsed_tail=bytes([40, 0x30]) + b"opaque" + bytes([41, 0x01]) + b"\x00" * 3),
    )
    add_config(
        "everything_kept",
        GlobalConfig(
            **{
                **full_config().__dict__,
                "findmy_config_raw": findmy(50),
                "length_prefixed_packets": drive_packets(),
                "unparsed_tail": bytes([60, 0x3F]) + b"\x01\x02\x03",
            }
        ),
    )
    add_config(
        "bwry_code_map",
        base_config(
            displays=[display(0, color_scheme=3, panel_ic_type=0x1D)],
            length_prefixed_packets=[
                lp(5, 0xB1, bytes([1, 1, 0, 0, 0, 0, 0, 3, 2, 1, 0, 0, 0])),
                lp(6, 0xB1, bytes([0, 1, 0, 0, 0, 0, 0, 0, 1, 3, 2, 0, 0])),
            ],
        ),
    )
    add_bytes("bg22_fixture", FIXTURE.read_bytes())

    base_pk = packets_of(base_config())
    legacy_wifi = b"OldNet".ljust(32, b"\x00") + b"pw".ljust(32, b"\x00") + b"\x02"
    add_bytes("legacy_wifi_65", wrap(base_pk + hdr(0, 0x26) + legacy_wifi))

    sys_b, mfr_b, pwr_b = base_pk[:24], base_pk[24:48], base_pk[48:80]
    disp = packets_of(base_config())[80:]
    led0 = hdr(2, 0x21) + bytes([0, 1, 5, 6, 7, 8, 0]) + bytes(15)
    disp2 = hdr(3, 0x20) + disp[2:4] + bytes([0x40, 0x01]) + disp[6:]
    add_bytes("out_of_order", wrap(led0 + disp2 + pwr_b + disp + mfr_b + sys_b))
    dup_disp = hdr(0, 0x20) + disp[2:4] + bytes([0x58, 0x02]) + disp[6:]
    add_bytes("duplicate_key", wrap(sys_b + mfr_b + pwr_b + disp + led0 + dup_disp))
    add_bytes("trailing_byte", wrap(base_pk + b"\x07"))
    add_bytes("truncated_lp", wrap(base_pk + hdr(9, 0xAE) + (50).to_bytes(2, "little") + b"short"))
    add_bytes("lp_header_cut", wrap(base_pk + hdr(9, 0xB1) + b"\x05"))
    add_bytes("no_display_allowed", wrap(sys_b + mfr_b + pwr_b), require_display=False)
    add_bytes("no_display_rejected", wrap(sys_b + mfr_b + pwr_b))
    add_bytes("missing_power", wrap(sys_b + mfr_b + disp))
    add_bytes("truncated_display", wrap(sys_b + mfr_b + pwr_b + disp[:20]))
    add_bytes("too_short", b"\x00\x00\x01\x00")
    add_bytes("tlv_too_short", b"\x00\x00\x01\x00\x00\x00")

    builder = {
        "version": 1,
        "minor_version": 4,
        "packets": [
            {"id": "1", "name": "system_config", "fields": {"ic_type": "2", "communication_modes": "0x5"}},
            {"id": 2, "fields": {"manufacturer_id": 3, "board_type": "0x2", "simple_config_configured_at": "1700000000"}},
            {"id": "4", "fields": {"battery_capacity_mah": "0x4b0", "reserved": "0xabc", "power_mode": " 2 "}},
            {
                "id": "32",
                "fields": {
                    "pixel_width": "0x320",
                    "pixel_height": 480,
                    "reserved_pin_3": "0x1ff",
                    "reserved": "0x0",
                    "color_scheme": "3",
                },
            },
            {"id": "32", "fields": {}},
            {"id": "38", "fields": {"ssid": "x" * 32, "password": "été", "server_port": 80}},
            {"id": "39", "fields": {"encryption_key": "000102030405060708090A0B0C0D0E0F", "encryption_enabled": "1"}},
            {"id": "39", "fields": {"encryption_key": ""}},
            {"id": "37", "fields": {"reserved": "0x0102030405060708090a0b0c0d", "reserved_pin_1": "0x105"}},
            {"id": "44", "fields": {"friendly_name": 12345}},
            {"id": "99", "fields": {"ignored": "1"}},
        ],
        "length_prefixed_packets": [{"number": "0x7", "id": 176, "body": " 0X0001 "}],
        "unparsed_tail": "0XAABB",
        "findmy_config_raw": "0x" + findmy(1).hex(),
    }
    add_import("builder_lenient", builder)
    add_import("old_names", json.loads(OLD_NAMES.read_text()))
    both = {"inputpin1": "0x5", "reserved_pin_1": "0x6", "reserved_pin_2": "0x7", "isused": "0x3", "input_flags": "0x1"}
    layout = {"cs_pin_2": "0x9", "reserved_pin_2": "0x8", "part_width": "600", "reserved": "0x01020304"}
    add_import("new_name_wins", dict(builder, packets=builder["packets"][:3] + [{"id": "32", "fields": layout}, {"id": "37", "fields": both}]))
    add_import("missing_display", {"packets": [{"id": "1", "fields": {}}, {"id": "2", "fields": {}}]})
    add_import("empty", {})
    bad_findmy = dict(builder, findmy_config_raw="0x0102")
    add_import("bad_findmy", bad_findmy)
    add_import("bad_tail", dict(builder, unparsed_tail="0xzz"))
    add_import("bad_lp_range", dict(builder, length_prefixed_packets=[{"number": 1, "id": "16", "body": ""}]))
    add_import("bad_lp_missing", dict(builder, length_prefixed_packets=[{"number": 1, "id": "176"}]))
    add_import("bad_reserved_hex", dict(builder, packets=builder["packets"][:3] + [{"id": "32", "fields": {"reserved": "0xqq"}}]))

    (OUT / "cases.json").write_text(json.dumps(cases, indent=2) + "\n")
    views["distinct"] = drive_views(base_config(length_prefixed_packets=distinct_packets()))
    (OUT / "drive_views.json").write_text(json.dumps(views, indent=2) + "\n")
    print(f"wrote {len(cases)} cases to {OUT}")


if __name__ == "__main__":
    main()

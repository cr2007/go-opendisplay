"""Golden frames from py-opendisplay protocol builders and parsers."""
import json
from opendisplay import protocol as p
from opendisplay.protocol import commands as c, responses as r

out = []
def add(name, args, frame):
    out.append({"name": name, "args": args, "frame": frame.hex()})

for s in (None, 1, 60, 65535):
    add("deep_sleep", [s or 0], c.build_deep_sleep_command(s))
for n in (0, 1, 199, 200, 201, 202, 400, 401, 1234, 3999):
    data = bytes((i * 7) & 0xFF for i in range(n))
    first, rest = c.build_write_config_command(data)
    add("config_write", [n], first + b"|" + b"|".join(rest) if rest else first)
for size, n, mx in ((48000, 10, 200), (48000, 194, 200), (48000, 195, 200), (96000, 500, 154)):
    comp = bytes((i * 13) & 0xFF for i in range(n))
    start, rest = c.build_direct_write_start_compressed(size, comp, mx)
    add("dw_start_compressed", [size, n, mx], start + b"|" + rest)
for refresh in (0, 1):
    add("dw_end", [refresh, -1], c.build_direct_write_end_command(refresh))
    add("dw_end", [refresh, 0xDEADBEEF], c.build_direct_write_end_with_etag(refresh, 0xDEADBEEF))
    add("pipe_end", [refresh, -1], c.build_pipe_write_end_command(refresh))
    add("pipe_end", [refresh, 0x01020304], c.build_pipe_write_end_command(refresh, 0x01020304))
for n in (0, 100, 181, 182, 500):
    stream = bytes((i * 3) & 0xFF for i in range(n))
    start, rest = c.build_direct_write_partial_start(0x11223344, 0x55667788, 1, 8, 16, 64, 32, stream)
    add("partial_start", [n], start + b"|" + rest)
for comp in (False, True):
    for part in (None, c.PipePartialRequest(0xA1B2C3D4, 8, 9, 800, 480)):
        f = c.build_pipe_write_start_command(comp, 32, 8, 244, 48000, partial=part)
        add("pipe_start", [int(comp), int(part is not None)], f)
add("pipe_data", [7, 3], c.build_pipe_write_data_command(7, b"\x01\x02\x03"))
add("auth1", [], c.build_authenticate_step1())
add("auth2", [], c.build_authenticate_step2(bytes(range(16)), bytes(range(16, 32))))

acks = []
for hs, mask, base in ((5, 0xF, 0), (255, 0xFFFFFFFF, 250), (3, 0b101, 258), (250, 0, 260), (0, 1, 256), (10, 0x80000001, 5)):
    acks.append({"hs": hs, "mask": mask, "base": base, "acked": sorted(r.unpack_ack_ranges(hs, mask, base))})
with open("../../protocol/testdata/golden.json", "w") as f:
    json.dump({"frames": out, "acks": acks}, f, indent=1)
print(len(out), "frames", len(acks), "acks")

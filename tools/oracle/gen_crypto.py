"""Golden vectors for the 2.x session crypto (fake keys only)."""
import json
from opendisplay import crypto

cases = []
for i in range(12):
    key = bytes((i * 17 + j) & 0xFF for j in range(16))
    cn = bytes((i * 31 + j * 3) & 0xFF for j in range(16))
    sn = bytes((i * 7 + j * 11 + 5) & 0xFF for j in range(16))
    dev = bytes([0, 0, i, 1])
    sk = crypto.derive_session_key(key, cn, sn, dev)
    sid = crypto.derive_session_id(sk, cn, sn)
    payload = bytes(range(i * 9 % 200))
    cmd = (0x0070 + i).to_bytes(2, "big")
    frame = crypto.encrypt_command(sk, sid, i * 1000, cmd, payload)
    assert crypto.decrypt_response(sk, frame) == (int.from_bytes(cmd, "big"), payload)
    cases.append({
        "key": key.hex(), "client_nonce": cn.hex(), "server_nonce": sn.hex(), "device_id": dev.hex(),
        "challenge": crypto.compute_challenge_response(key, sn, cn, dev).hex(),
        "session_key": sk.hex(), "session_id": sid.hex(),
        "server_proof": crypto.compute_server_proof(sk, sn, cn, dev).hex(),
        "counter": i * 1000, "cmd": cmd.hex(), "payload": payload.hex(), "frame": frame.hex(),
    })
with open("../../testdata/crypto_golden.json", "w") as f:
    json.dump(cases, f, indent=1)
print(len(cases), "cases")

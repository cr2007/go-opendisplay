# Roadmap research: items that this repository cannot verify yet

Date: 2026-11-25. This note covers the roadmap items that the tested display cannot prove.
For each item it gives the facts, the sources and the decision. Code for these items waits for
hardware that can check it.

Sources (read only):

| Short name | Repository | Revision |
|---|---|---|
| fw | OpenDisplay/Firmware (2.x) | 2cd03db (release 2.27.1) |
| fwu | OpenDisplay/Firmware_Unified (3.0) | bfdd098; tag 3.0.2 = a519151 |
| pyod | OpenDisplay/py-opendisplay | ba993f4 (v8.2.0); same lines at 307b3cb (v8.3.1) |
| tinygo | tinygo.org/x/bluetooth | v0.17.0 |
| BlueZ, Linux | bluez/bluez, torvalds/linux master | 2026-11-23, 2026-11-24 |

The tested display: ESP32-S3, 800x480 mono, firmware 2.27.1, BLE only (communication modes 0x01,
no Wi-Fi packet), battery power mode, deep sleep off (`deep_sleep_time_seconds` 0).

## 1. Shorter BLE connection interval

Status: researched. No client change.

- The 2.x firmware asks for no interval: "The central chooses it; this firmware requests none"
  (fw `src/ble_transport.h:112-115`). The ESP32 link setup asks only for 2M PHY and data length
  (fw `src/ble_transport_esp32.cpp:596-621`).
- Linux picks 30 to 50 ms for a new LE link (Linux `net/bluetooth/hci_core.c:2475-2478`). We
  measured 45 ms with btmon. This interval is the jitter of the buzzer frame gap (5 to 35 ms).
- A program without root cannot set the interval on Linux. BlueZ has no D-Bus method for it. The
  other ways need root or CAP_NET_ADMIN: `[LE] MinConnectionInterval` in `main.conf` (BlueZ
  `src/main.conf:235-240`), debugfs `conn_min_interval` (Linux `hci_debugfs.c:1230-1236`), or the
  management command Load Connection Parameters (BlueZ `doc/mgmt-protocol.rst:2220-2264`).
- The debugfs values are only defaults. The kernel copies them into per-device parameters when it
  creates them (Linux `hci_core.c:2276-2277`), and a connect uses the per-device values when they
  exist (`hci_sync.c:7177-7182`). Test on 2026-11-26: with debugfs at 6 to 12 (7.5 to 15 ms), all
  12 create commands to the display still asked for 30 to 50 ms, and every link ran at 45 ms
  (btmon). So a change needs the per-device parameters too, for example Load Connection Parameters.
- tinygo `RequestConnectionParams` returns nil and does nothing on Linux (tinygo
  `gap_linux.go:552-561`). `Connect` ignores its parameters.
- Without root, the peripheral must ask. Linux accepts an L2CAP Connection Parameter Update
  Request (Linux `l2cap_core.c:5025-5062`), and BlueZ applies a PPCP characteristic (BlueZ
  `profiles/gap/gas.c:138-205`). Firmware 3.0 on nRF asks for 7.5 to 15 ms on every connect (fwu
  `targets/nordic-zephyr/src/opendisplay_ble.c:306`).

Measurement (2026-11-26, Go `odbench device`, 12 runs in ABBA order). A root helper set the
debugfs defaults and loaded the display's per-device values (Load Connection Parameters) for each
mode. btmon shows the interval of each link: 45 ms for "default" (30 to 50 ms asked) and 15 ms for
"fast" (7.5 to 15 ms asked; the controller took the top). Median (IQR) in ms:

| Stage | 45 ms (n = 6) | 15 ms (n = 4) | Ratio |
|---|---|---|---|
| auth | 224 (192 to 224) | 61 (59 to 66) | 0.27 |
| fw_version | 90 (89 to 91) | 39 (30 to 49) | 0.43 |
| config_read | 142 (141 to 143) | 40 (38 to 43) | 0.28 |
| transfer | 5687 (5539 to 6122) | 2917 (2825 to 3019) | 0.51 |
| connect (scan and GATT) | 4773 (3145 to 5748) | 4803 (4036 to 5549) | 1.01 |
| refresh_wait | 4187 (4186 to 4187) | 4185 (4174 to 4186) | 1.00 |
| total | 19692 (18176 to 19940) | 16054 (15241 to 17937) | 0.82 |

- The IQRs of auth, fw_version, config_read, transfer and total do not overlap. The transfer is
  twice as fast, so the link, not the display's flash write, limits it at 45 ms.
- Connect and refresh do not change. The scan and the panel set them.
- 2 of 6 connects at 15 ms failed with HCI reason 0x3e (Connection Failed to be Established): the
  display did not answer in the first 6 connection events, 90 ms at 15 ms. 0 of 6 failed at 45 ms.
  So the 15 ms group has n = 4, under the planned 5. The gaps are much larger than the IQRs.

Decision: the lever is the firmware. An upstream proposal for 2.x ESP32: call
`ble_gap_update_params` after connect, as firmware 3.0 does on nRF. A short interval asked after
the connect keeps the 45 ms window for the link setup, so it also avoids the 0x3e failures above.
`MinConnectionInterval` and `MaxConnectionInterval` in `/etc/bluetooth/main.conf` set only the
defaults, as debugfs does (see above). This tool does not change system settings.

## 2. LAN transport (TCP and TLS-PSK)

Status: not built. The tested display has no LAN.

- LAN is in 2.x since protocol 2.2 (fw `include/opendisplay_protocol.h:82-92`,
  `src/wifi_service.cpp`). Only ESP32-S3 builds with PSRAM and `-DOPENDISPLAY_ENABLE_WIFI` have it
  (fw `platformio.ini`, `src/wifi_service.h:6-33`).
- It runs only when `communication_modes` bit 2 is set, config packet 0x26 is present and the SSID
  is not empty (fw `src/wifi_service.cpp:786-808`).
- Framing: `[len:2 LE][payload]`, payload 1 to 4094 bytes, the same command frames as BLE. No pipe
  (0x80) on LAN. One client at a time, 30 s idle timeout (fw `opendisplay_protocol.h:915-987`).
- Plaintext TCP on `server_port` (default 2446), or TLS-PSK on `server_port + 1`. TLS uses
  ECDHE-PSK with AES-128-CBC-SHA256, identity `opendisplay`, PSK = AES-CMAC(key,
  "opendisplay-tls-psk") (fw `src/wifi_service.cpp:72-77`, `src/encryption.cpp:213-224`).
- Upstream marks LAN as never checked on hardware (fwu `docs/HARDWARE_VERIFICATION_CHECKLIST.md:816-818`).
- Go `crypto/tls` has no ECDHE-PSK cipher suite. Its PSK code is TLS 1.3 session resumption only.
  TLS-PSK needs a TLS stack outside the standard library.

Decision: wait for a display with LAN turned on. That needs a config write with Wi-Fi details,
which is the owner's decision. Plaintext TCP is small (a `net.Conn` transport with the length
prefix). TLS-PSK needs a dependency choice first.

## 3. NFC endpoint

Status: not built. No 2.x firmware has it.

- Opcode 0x0083 reads or writes the NDEF record of an NFC Type 2 tag. Sub-commands READ 0x00,
  WRITE 0x01, WRITE_START 0x10, WRITE_DATA 0x11, WRITE_END 0x12 (fw
  `include/opendisplay_protocol.h:659-679`).
- 2.x treats 0x0083 as unknown on every target (fw `src/communication.cpp:665-672`). A 2.x config
  parser stops at packet 0x2A (fw `src/config_parser.cpp:691-693`).
- 3.0 has it on BG22 (TNB132M over I2C) and on nRF (the SoC NFCT). ESP32 builds turn it off (fwu
  `targets/esp32-idf/main/CMakeLists.txt:321`). No upstream test board has an NFC antenna (fwu
  `docs/HARDWARE_VERIFICATION_CHECKLIST.md:993`).

Decision: research only, until a 3.0 board with NFC exists.

## 4. Firmware updates (SMP and Silabs OTA)

Status: not built. Never flash the only test display.

| Target | Update path | Source |
|---|---|---|
| 2.x ESP32 | None. `ENTER_DFU` only restarts. | fw `src/device_control.cpp:981-985` |
| 2.x nRF52840 | Adafruit bootloader, Nordic Legacy DFU | fw `src/device_control.cpp:948-978` |
| 2.x and 3.0 EFR32BG22 | Silicon Labs AppLoader, `.gbl` | fwu `docs/UPGRADING.md:172-203` |
| 3.0 ESP32, nRF52840, nRF54 | mcumgr SMP over BLE | fwu `docs/UPGRADING.md:88-170` |

Image protection in 3.0.2 (fwu `docs/UPGRADING.md:32-56`, release manifest):

- nRF: MCUboot test swap with revert, but signed with the public MCUboot debug key.
- ESP32: unsigned, app rollback. The upstream docs disagree on whether rollback was tested.
- BG22: unsigned, no rollback slot. One BG22 unit needed a debugger after a bad test image (fwu
  `docs/RELEASE_CHECKLIST_3.0.md:26-27`).

Decision: the tested display (2.x ESP32) has no OTA path. SMP needs a 3.0 device. A first version
must refuse an unsigned image on a target without rollback, and must ask before it writes.

## 5. Firmware 3.0

Status: not built. No 3.0 device to test.

- 3.0.0 to 3.0.2 are releases of Firmware_Unified (2026-11-15). The titles say "V3 test". The
  upstream docs say no image stamped 3.0.0 has run on a board (fwu `docs/UPGRADING.md:12-13`).
- The move from 2.x erases the config and the key on ESP32 and nRF52840 (fwu `docs/UPGRADING.md:15-19`).
- An unclaimed 3.0 device still answers 2.x commands, and drive mode 0 is the 2.x frame (fwu
  `docs/CONFIG_DRIVEN_DISPLAY.md:40-70`).
- A full config write from a 2.x client removes the drive packets (0xAE to 0xB3) and the panel
  stays blank (fwu `CHANGELOG.md:44-47`). A client must read READ_IDENT (0x0046) before it writes a
  config to an unknown device.
- A claimed device answers 0x0050 with status 0x05 (V2 required) and gated commands with FE (fwu
  `docs/SECURITY_V2.md:2727-2733`). SEC2 uses P-256 ECDH, AES-CMAC and AES-CCM with separate keys
  per direction (fwu `docs/SECURITY_V2.md:1886-1912`).

Decision: what exists now is the NEEDS_MIGRATION hint. The next safe step is READ_IDENT, plus a
refusal to write a config to a config-driven device.

## 6. Deep sleep timing

Status: not measured. Sleep is off on the tested display.

- Sleep needs `power_mode` 1 and `deep_sleep_time_seconds` above 0 (at most 65535 s, about
  18.2 h). `sleep_timeout_ms` sets the awake window (0 means 10 s). `min_wake_time_seconds` sets the
  window after a button wake (0 means 120 s). (fw `include/opendisplay_structs.h:526-545`,
  `src/main.h:305,315`)
- The radio is off during sleep. A client can connect only inside the awake window. The device
  wakes on the timer, a button (unless `sleep_flags` bit 0 is set) or an RTC alarm (fw
  `src/main.cpp:1245-1273`). Each wake loses the encryption session.
- Command 0x0053 has a 60 s floor. A client must read a disconnect after it as success (fw
  `src/device_control.cpp:994-1021`).

Decision: a test turns the display unreachable for the sleep time. A safe test uses a short timer
(120 s), button wake on, and an owner nearby. It is not run without the owner's go-ahead.

## 7. Upstream: one nonce for both directions

Status: open upstream. The roadmap reference was wrong: Firmware issue #169 is the 3.0 wish list
with one line on this. The analysis is in Firmware draft pull request #84 and in fwu
`docs/FOLLOWUPS.md:527-600`.

- 2.x builds the CCM nonce as `session_id(8) || counter(8, big endian)` in both directions, under
  one session key. Both counters start at 0 after authentication (fw `src/encryption.cpp:123-128,
  195-205, 696, 810-816`; pyod `crypto.py:95-97`, `device/channel.py:94,145,179-180`). So command N
  and response N use the same key and nonce.
- Risk: a sniffer that records both frames gets the XOR of the two plaintexts, and the CCM tag is
  weaker. An ACK has the same AAD as its command, so a command frame can pass as a response.
- go-opendisplay refuses a response counter at or below the last one (session.go), which stops
  replays. It cannot stop a reflected command with a new counter. Only a firmware change can fix it.
- Pull request #84 Part B makes bit 0x80 of `nonce[8]` a direction flag. 3.0 SEC2 already uses
  separate keys and a direction byte.

Decision: no client change. A draft comment for pull request #84 is ready (below). It is not posted.

> In 2.x, command N and response N are sealed under the same key and the same CCM nonce
> (`session_id || counter`, both counters start at 0). Device: `src/encryption.cpp:195-205`,
> `:810-816`, `:123-128`, `:696`. Client: py-opendisplay `crypto.py:95-97`, `:109-110`.
> I support Part B (bit 0x80 of `nonce[8]` set from device to client). py-opendisplay takes the
> response nonce from the frame and checks no direction (`crypto.py:136-139`), so the device change
> can ship first. The device should reject a command with the bit set before the CCM check. A
> client should not require the bit, because old devices do not set it. I can send test vectors.

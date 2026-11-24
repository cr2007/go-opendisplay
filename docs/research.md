# OpenDisplay firmware and protocol research

Date: 2026-11-22. Scope: firmware 2.x, firmware 3.x, the protocol header, the Python
reference, and the Go port. Read only. No device was used. No clone code was run.

Status key:

- **verified**: the claim was read in the source or spec. Lead spot-checks are marked.
- **unverified**: a comment, a doc, or a secondary source only.
- **contradicted**: two sources disagree. Both are cited.
- **not found**: the search found nothing. The places searched are listed.

Citation key: `S<n>:<path>:<line>` cites a source in the table below. `go-opendisplay code:<path>:<line>`
cites this repo.

## 1. Source table

| ID | Source | Version or commit | Used for | Status |
|---|---|---|---|---|
| S1 | opendisplay-protocol `src/opendisplay_protocol.h` | protocol 2.2 (lines 265-267), commit 1080d79 | Canonical opcode list and wire rules | verified |
| S2 | opendisplay-protocol `src/opendisplay_structs.h` | commit 1080d79 | Config and struct layouts | verified |
| S3 | Firmware (2.x) | commit 2cd03db | 2.x dispatch, handlers, panel code | verified |
| S4 | Firmware 2.x `include/opendisplay_protocol.h` | sha256 cde3a729, same as S1 | Vendored header check | verified (hash match) |
| S5 | Firmware_Unified (3.x) `shared/protocol/opendisplay_protocol.h` | protocol 2.4 (lines 327-329), commit f6d3a83 | 3.x opcodes 0x0046, 0x0047-0x004D, 0x0054-0x0057, 0x0084, 0x0085 | verified |
| S6 | Firmware_Unified 3.x `shared/core/od_dispatch.c`, `od_dispatch_ops.h` | commit f6d3a83 | 3.x routing table | verified |
| S7 | py-opendisplay | commit ba993f4 | Python reference functions | verified |
| S8 | go-opendisplay (this repo) | read only | Go functions | verified |
| S9 | GitHub issue trackers (`gh`), OpenDisplay org | accessed 2026-11-22 | Known issues | verified (body read) |
| S10 | In-repo docs (Firmware `docs/`, protocol `docs/`) | as S3, S1 | Design intent only | unverified unless code confirms |
| S11 | Go module proxy and GitHub API for audio libraries | accessed 2026-11-22 | Library facts | verified per row in section 6 |
| S12 | Vendor web pages and panel datasheets | not read | None in this public doc | not read (see private file) |

Lead spot-checks (read again by the lead on 2026-11-22):

- `Firmware/src/device_control.cpp:1001-1009`: 60 s override floor.
- `Firmware/src/device_control.cpp:402`: `grouprepeats = group_repeats + 1`.
- `opendisplay-protocol/src/opendisplay_structs.h:1135`: "255 = repeat forever".
- `opendisplay-protocol/src/opendisplay_protocol.h:521-522`: 0x0072 refresh text.
- `Firmware/src/display_service.cpp:2503-2504`: uncompressed END, no byte count check.
- `Firmware/src/command_queue.cpp:55-59`: dispatcher drops frames above `MAX_COMMAND_SIZE`.
- `Firmware/src/buzzer_control.cpp:17`: 30000 ms total cap.
- `Firmware/src/buzzer_hw.cpp:99-100`: 10-bit ESP32 duty, 1023 maximum.
- `Firmware/src/display_service.cpp:915-937`: refresh wait loop bound.
- `protocol/protocol.go:33` (S8): `CmdDeepSleep = 0x0053`.
- `py-opendisplay/src/opendisplay/protocol/commands.py:48`: `DEEP_SLEEP = 0x0053`.

Lead spot-check result: all twelve matched the cited text.

## 2. Summary of decision-relevant findings

1. **Version.** The 2.27.1 version does not appear in any clone source. The 2.x source default
   is `BUILD_VERSION "1.0.0"` (`Firmware/src/communication.cpp:252-254`, verified). The string
   `2.27.1` appears only in the body of upstream issue opendisplay-protocol #15 (S9, verified).
2. **3.x opcodes are not in the canonical 2.2 header.** Opcodes 0x0046 (READ_IDENT) and 0x0085
   (DRIVE_WRITE_START) appear only in the 3.x header, protocol 2.4 (S5, `@since 2.3`, verified).
   No 2.x handler exists for either (section 3, verified).
3. **Contradicted: deep sleep opcode in one nRF comment.** A 3.x nRF comment says the Python
   library sends 0x0052 (`Firmware_Unified/targets/nordic-zephyr/src/od_cmd_device.c:158`, verified).
   The Python and Go code send 0x0053 (S7 `commands.py:48`, S8 `protocol/protocol.go:33`, verified).
4. **2.x deep sleep floors the host override to 60 s.** `Firmware/src/device_control.cpp:1001-1009`
   (verified, lead checked). The spec gives a valid range of 1 to 65535 s with a client floor of
   10 s (S1 `opendisplay_protocol.h:450-451, 475-476`). Contradicted.
5. **LED repeat value 255 is not "forever".** The spec says 255 means repeat forever
   (S2 `opendisplay_structs.h:1135`). The code adds 1 (`device_control.cpp:402`, lead checked).
   Wire 254 gives 255 groups. Wire 255 wraps to 0 groups, so nothing flashes. Contradicted.
6. **Buzzer payload limit.** The 2.x dispatcher drops any frame over 256 bytes
   (`command_queue.cpp:55-59`, lead checked). Encrypted, a 244-byte frame leaves 213 payload
   bytes, which is 104 steps (verified by arithmetic from `communication.cpp:752, 765-768`).
   The Python code and design doc state 120 steps (contradicted).
7. **Partial refresh on 2.x** does not check `partial_update_support` at all (verified,
   `display_service.cpp` has no read of it). The client-side rule that value 2 means "full frame"
   is in `py-opendisplay/src/opendisplay/partial.py:83-115` (verified, client code only).
8. **Two spec-versus-code contradictions for image END (0x0072).** The refresh byte text is
   wrong (section 4). An uncompressed mono full frame refreshes with whatever bytes arrived
   (`display_service.cpp:2503-2504`, lead checked). The spec says a NACK is sent on missing bytes
   (S1 `opendisplay_protocol.h:527-528`). Contradicted.
9. **Auth reply for gated commands.** The code sends `[0x00][cmd][0xFE]` when a session is
   missing (`communication.cpp:747`, lead checked). The spec says `[0xFE][cmd_echo]`
   (S1 `opendisplay_protocol.h:190-191`). Contradicted.

## 3. Question 1: parity table

Canonical opcodes are the `#define CMD_*` lines in S1 (lines 292-691). 0x0046 and 0x0085 are in S5.

Gap class key:

- **safe to add on 2.x**: the 2.x firmware has the handler. Only host-side work is missing.
- **risky**: a 2.x behaviour differs from the spec or from 3.x in a way that can break a client.
  The reason is given.
- **needs 3.x**: the 2.x firmware has no handler.

2.x handler paths are under `Firmware/src/`. 3.x hook names are in `shared/core/od_dispatch_ops.h`.
"n/a" means no function exists in that tree.

| Opcode | Name | 2.x handler | 3.x handler | py-opendisplay | Go port | Gap class |
|---|---|---|---|---|---|---|
| 0x000F | REBOOT | `communication.cpp:835-838` (inline) | `od_cmd_app_reboot` | `protocol/commands.py:170` | `device.go:262` | safe to add on 2.x |
| 0x0040 | CONFIG_READ | `communication.cpp:839`, `504` | `od_cmd_app_config_read` | `device/config_read.py:61` | `device.go:192` | safe to add on 2.x |
| 0x0041 | CONFIG_WRITE | `communication.cpp:842`, `555` | `od_cmd_app_config_write` | `device/facade.py:1175` | `device.go:208` | safe to add on 2.x |
| 0x0042 | CONFIG_CHUNK | `communication.cpp:845`, `619` | `od_cmd_app_config_chunk` | `device/facade.py:1175` | `device.go:214` | safe to add on 2.x |
| 0x0043 | FIRMWARE_VERSION | `communication.cpp:734`, `471` (early return) | `od_cmd_app_firmware_version` (plaintext, `od_dispatch.c:309-322`) | `device/facade.py:689` | `device.go:183` | safe to add on 2.x |
| 0x0044 | READ_MSD | `communication.cpp:848`, `428` (after the encryption gate) | `od_cmd_app_read_msd` (plaintext, `od_dispatch.c:145`) | `device/facade.py:759` | `device.go:241` | **risky**: 2.x answers after the auth gate. 3.x answers plaintext. Spec says plaintext on one target only (`opendisplay_protocol.h:361`). Contradicted. |
| 0x0045 | CONFIG_CLEAR | `communication.cpp:851`, `606` | `od_cmd_app_config_clear` | `device/facade.py:1258` | `device.go:236` | safe to add on 2.x |
| 0x0046 | READ_IDENT (S5 only) | not found (default branch, `communication.cpp:922-924`) | `od_cmd_app_read_ident`, `shared/core/od_cmd_ident.c:37` | `device/facade.py:718` | `device.go:253` | **needs 3.x** |
| 0x0050 | AUTHENTICATE | `communication.cpp:729`, `encryption.cpp:595` | not in ops table. `od_sec2_command` refuses with `[00][50][03]` or `[00][50][05]` (`od_sec2.c:1143-1148`) | `device/channel.py:102` (legacy) and a separate SEC2 path | `session.go:96` | **risky**: a 2.x session cannot succeed on 3.x. Go has no SEC2 path. |
| 0x0051 | ENTER_DFU | `communication.cpp:854`, `device_control.cpp:948` (ESP32 only restarts, `:978-983`) | `od_cmd_app_enter_dfu` | `device/facade.py:935` | const only (`protocol/protocol.go:31`) | safe to add on 2.x (Go function missing) |
| 0x0052 | POWER_OFF | `communication.cpp:857`, `device_control.cpp:1034` | `od_cmd_app_power_off` | `device/facade.py:890` | `device.go:278` | **risky**: 2.x also cuts power on a MOSFET latch (section 4). Spec says D-FF only. |
| 0x0053 | DEEP_SLEEP | `communication.cpp:860`, `device_control.cpp:989` | `od_cmd_app_deep_sleep` | `device/facade.py:822` | `device.go:266` | **risky**: 60 s override floor and NACK rules differ from spec (section 4) |
| 0x0070 | DIRECT_WRITE_START | `communication.cpp:863`, `display_service.cpp:2261` | `od_xfer_direct_start` | `protocol/commands.py:238` | `protocol/protocol.go:321` | safe to add on 2.x |
| 0x0071 | DIRECT_WRITE_DATA | `communication.cpp:866`, `display_service.cpp:2405` | `od_xfer_data` | `protocol/commands.py:363` | `upload.go:124` | safe to add on 2.x |
| 0x0072 | DIRECT_WRITE_END | `communication.cpp:869`, `display_service.cpp:2464` | `od_xfer_end` | `protocol/commands.py:388` | `protocol/protocol.go:327` | **risky**: refresh byte text and missing-byte NACK differ from spec (section 4) |
| 0x0073 | LED_ACTIVATE | `communication.cpp:872`, `device_control.cpp:555` | `od_cmd_app_led_activate` | `device/facade.py:997` | `device.go:314` | **risky**: group repeat 255 and short-pattern rules differ from spec (section 4) |
| 0x0075 | LED_STOP | `communication.cpp:875`, `device_control.cpp:600` | `od_cmd_app_led_stop` | not found (searched `py-opendisplay/src`) | `device.go:323` | safe to add on 2.x (py gap only). Stop NACK rule differs from spec. |
| 0x0076 | PARTIAL_WRITE_START | `communication.cpp:878`, `display_service.cpp:2302` | `od_xfer_partial_start` (stub NACKs when `OD_CAP_PARTIAL=0`, `od_xfer_partial.c:352`) | `protocol/commands.py:316` | `protocol/protocol.go:336` (no non-test caller) | safe to add on 2.x (Go builds the frame but never sends it) |
| 0x0077 | BUZZER | `communication.cpp:881`, `buzzer_control.cpp:279` | `od_cmd_app_buzzer` (NACK on Silabs and Telink) | `device/facade.py:1051` | `device.go:328` | safe to add on 2.x. Melody limits in section 5. |
| 0x0080 | PIPE_WRITE_START | `communication.cpp:884`, `display_service.cpp:2826` | `od_pipe_start` | `protocol/commands.py:441` | `protocol/protocol.go:355` | safe to add on 2.x. Spec says Firmware only (`opendisplay_protocol.h:617`). 3.x routes it on more targets. |
| 0x0081 | PIPE_WRITE_DATA | `communication.cpp:887`, `display_service.cpp:3001` | `od_pipe_data` | `protocol/commands.py:516` | `protocol/protocol.go:374` | safe to add on 2.x |
| 0x0082 | PIPE_WRITE_END | `communication.cpp:919`, `display_service.cpp:3093` | `od_pipe_end` | `protocol/commands.py:542` | `protocol/protocol.go:377` | safe to add on 2.x. Refresh byte matches spec (`opendisplay_protocol.h:643-644`). |
| 0x0083 | NFC_ENDPOINT | not dispatched (`communication.cpp:670, 832-833`) | `od_nfc_frame` (OD_CAP_NFC=0 on ESP32 and Telink) | `protocol/commands.py:568` | const only (`protocol/protocol.go:44`) | **needs 3.x** |
| 0x0085 | DRIVE_WRITE_START (S5 only) | not found (searched `Firmware/src`, `include`, `lib`, `variants`) | `od_cmd_app_drive_write_start`, `shared/core/od_cmd_drive.c:88` (silent when `OD_CAP_DRIVE_WRITE=0`) | `device/drive_write.py:51` | const only (`protocol/protocol.go:45`) | **needs 3.x** |
| 0x0084 (S5 only) | SPI_RAW | not found | `od_cmd_app_spi_raw`, `shared/core/od_cmd_spi_raw.c:58` | generic `device/facade.py:1249` | generic `device.go:338` | **needs 3.x** |
| 0x0047-0x004B (S5 only) | FLASH_INFO to FLASH_DISPLAY | not found | `od_cmd_app_flash_*` (BG and nRF52840 only, `od_cmd_flash.c` and `od_cmd_flash.c` in nordic-zephyr) | not found | not found | **needs 3.x** |
| 0x004C-0x004D (S5 only) | ACTION_INFO, ACTION_FIRE | not found | `od_cmd_app_action_info`, `od_cmd_app_action_fire` (`shared/core/od_cmd_action.c:19, 38`) | not found | not found | **needs 3.x** |
| 0x0054-0x0057 (S5 only) | SEC_STATUS, SEC_CLAIM, SEC_AUTH, SEC_KEY | not found | `od_sec2_command` (`od_sec2.c:1135`), `od_sec2_key_cmd` (`od_sec2.c:1214`) | `device/facade.py:745`, `sec2/claim.py:58`, `sec2/session.py:164`, `sec2/keys.py:48` | not found | **needs 3.x** |

Config packet types. The canonical header lists types only as comments (`opendisplay_protocol.h:272-279`).
The 2.x parser is `Firmware/src/config_parser.cpp:376-646`.

| Type | Name | 2.x parser | 3.x | py-opendisplay | Go port | Gap class |
|---|---|---|---|---|---|---|
| 0x01 | system | `:376` | `od_config.c:116` | `protocol/config_parser.py:235` | `config/config.go:159` | safe to add on 2.x |
| 0x02 | manufacturer | `:386` | `:119` | `:237` | `:161` | safe to add on 2.x |
| 0x04 | power | `:396` | `:122` | `:239` | `:163` | safe to add on 2.x |
| 0x20 | display | `:406` | `:126` | `:241` | `:165` | safe to add on 2.x |
| 0x21 | led | `:420` | `:132` | `:243` | `:167` | safe to add on 2.x |
| 0x23 | sensor | `:436` | `:138` | `:245` | `:169` | safe to add on 2.x |
| 0x24 | data_bus | `:450` | `:144` | `:247` | `:171` | safe to add on 2.x |
| 0x25 | binary_inputs | `:464` | `:150` | `:249` | `:173` | safe to add on 2.x |
| 0x26 | wifi | `:540` | `:211` (gated) | `:251` | `:175` | needs 3.x for the 3.x build flag set |
| 0x27 | security | `:646` | `:227` | `:253` | `:184` | safe to add on 2.x |
| 0x28 | touch | `:478` | `:163` (gated) | `:255` | `:186` | safe to add on 2.x |
| 0x29 | passive_buzzer | `:492` | `:174` (gated) | `:257` | `:188` | safe to add on 2.x |
| 0x2A | nfc | **absent**. Unknown types stop parsing (`config_parser.cpp:691-693`). | `:185` (gated) | `:259` | `:190` | **risky**: a 2.x device stops parsing at this type |
| 0x2B | flash | `:526` | `:156` | `:261` | `:192` | safe to add on 2.x |
| 0x2C | data_extended | `:506` | `:196` | `:263` | `:194` | safe to add on 2.x |
| 0x2D | findmy | not found | `:219` (gated) | raw only | raw only (`config/packets.go:32`) | needs 3.x |
| 0xAE | display_mode | not found | `od_cfg_index.c:85` | `models/panel_drive.py:36` | `config/drive.go:11` | needs 3.x |
| 0xAF | display_lut | not found | `od_cfg_index.c:86` | `models/panel_drive.py:37` | `config/drive.go:12` | needs 3.x |
| 0xB0 | display_calibration | not found | `od_cfg_index.c:87` | `models/panel_drive.py:38` | `config/drive.go:13` | needs 3.x. Possible contradiction: S2 comment says the device skips 0xB0. The index code adds it (use path not checked). |
| 0xB1 | display_panel | not found | `od_cfg_index.c:88` | `models/panel_drive.py:39` | `config/drive.go:14` | needs 3.x |
| 0xB2 | action_table | not found | `od_cfg_index.c:89` | `models/panel_drive.py:40` | `config/drive.go:15` | needs 3.x |
| 0xB3 | display_controller | not found | `od_cfg_index.c:91` | `models/panel_drive.py:41` | `config/drive.go:16` | needs 3.x |

Reserved type IDs 0x2E to 0x31 are in S5 (`structs.h:461`). Types 0x2D and 0xAE to 0xB3 are not in
S1 comments. 3.x steps over unknown types 0x80 and above (`od_cfg_index.c:92-98`, agent-read).

Note for the Go port: the Go port treats only some replies as plaintext. `go-opendisplay code:device.go:128`
(read by the parity agent). The plaintext rule is for 0x0043 and 0x0050 only. This is inferred from a
comment and is **unverified** against 3.x behaviour for 0x0044 and 0x0046.

## 4. Question 2: ESP32-S3 board with an 800x480 mono panel on 2.x

No board or vendor product names appear in this section. The private file names the boards.

### 4.1 Which 2.x panel types are 800x480 and mono

The 2.x type map is `Firmware/src/display_service.cpp:797-870` (verified). Bit depth is taken from
the config colour scheme, not from the type ID (`display_service.cpp:1807-1820`, verified).
Mono schemes return 1 bit.

| Type ID | Panel class | Bit depth | Status |
|---|---|---|---|
| 0x0014 | 800x480 mono | 1 | mono inferred from the code name only (`display_service.cpp:817`, unverified) |
| 0x0015 | 800x480 4-gray | 2 | verified (`display_service.cpp:818`) |
| 0x0016 | 800x480 4-gray, second variant | 2 | verified (`display_service.cpp:819`) |
| 0x0022 | 800x480 7-colour | colour | verified colour comment (`display_service.cpp:831`) |
| 0x0023 | 800x480 6/7-colour | colour | verified (`display_service.cpp:832`) |
| 0x0026 | 800x480 3-colour | colour | verified (`display_service.cpp:835`) |
| 0x0027 | 800x480 mono (B/W) | 1 | verified comment (`display_service.cpp:836`, `include/opendisplay_structs.h:644`) |
| 0x0028 | 800x480 4-gray | 2 | verified (`display_service.cpp:837`, `boot_screen.cpp:567`) |
| 0x0037 | 800x480 colour | colour | verified (`display_service.cpp:852`) |
| 0x003B | 800x480 mono (second generation) | 1 | mono inferred from the code name only (`display_service.cpp:856`, unverified) |
| 0x003C | 800x480 4-gray (second generation) | 2 | verified (`display_service.cpp:857`) |
| 0x0040 | 800x480 7-colour | colour | verified (`display_service.cpp:861`) |
| 0x0045 | 800x480 mono (controller detected at run time) | 1 | verified (`display_service.cpp:866`, `panel_ssd2677.h:6-17`) |
| 0x0046 | 800x480 4-gray (controller detected at run time) | 2 | verified (`display_service.cpp:867`, `panel_ssd2677.cpp:249-251`) |

Types 0x0045 and 0x0046 are 800x480 mono and 4-gray. The 2.x firmware picks the controller at run
time. It reads register 0x70 and uses 0x07 for one controller family (`panel_ssd2677.cpp:131-199`,
verified). Controller family names are in section 4.6.

### 4.2 Refresh modes and code paths

Refresh mode values used by the 2.x handlers:

- The refresh byte is in the END payload only (0x0072 and 0x0082). The START (0x0076) has no
  refresh byte (`display_service.cpp:128-129, 2317-2325`, verified).
- Full-frame END (0x0072, 0x0082): byte value 1 means FAST. Any other value, or no byte, means FULL
  (`display_service.cpp:2532-2533`, verified).
- Partial END (0x0072 after 0x0076, and a partial 0x0082): 0 means FULL, 1 means FAST, and an
  absent or other byte means PARTIAL (`display_service.cpp:2487-2489, 3134-3136`, verified).
- Auto-complete when all bytes arrive: FULL (`display_service.cpp:2456-2457, 3039-3043`, verified).
- Boot refresh: FULL (`display_service.cpp:585`, verified).

Run paths for an 800x480 panel:

- Partial, mono 0x0027: custom LUT, DISP_CTRL2 = 0xDC, MASTER_ACTIVATE
  (`display_service.cpp:3464-3469`, verified). The 4-gray type does not take this branch.
- Partial, controller path (0x0045, 0x0046): DISP_CTRL2 by mode (FULL 0xF7, FAST 0xD7, PARTIAL 0xFF),
  then MASTER_ACTIVATE (`display_service.cpp:3470-3477`, verified).
- Partial, other types: `bbepRefresh(&bbep, mode)` then `waitforrefresh(60)`
  (`display_service.cpp:3480-3482`, verified). The library body is not in the 2.x clone.
- Controller path for every mode: PON, wait busy, DRF. The code comment says every mode is a full
  refresh (`panel_ssd2677.cpp:399-409`, verified).

**Contradicted: refresh byte in the spec.** The spec says `refresh: 0=FULL, 1=FAST/PARTIAL`
(S1 `opendisplay_protocol.h:521-522`). The code uses 1 for FAST in both session types. PARTIAL is
selected by an absent or other byte in a partial session (`display_service.cpp:2487-2489`).
The 0x0082 text matches the code (S1 `opendisplay_protocol.h:643-644`).

### 4.3 Partial update rules

- `partial_update_support` values: 0 NONE, 1 SUPPORTED, 2 FULL_FRAME (enum comment,
  `include/opendisplay_structs.h:568-573`, unverified as a rule).
- The 2.x firmware reads the value only for logging and the boot footer
  (`config_parser.cpp:798`, `boot_screen.cpp:830`, verified). The 0x0076 and 0x0080 handlers never
  read it (grep, verified).
- The client rule for value 2: partial refresh makes the rectangle the whole panel. Only the MONO
  scheme tries partial (`py-opendisplay/src/opendisplay/partial.py:83-115`, verified, client code).
  The stated reason is that the firmware white-fills controller RAM at partial start.
- The firmware white-fills both planes unless the rectangle is the full panel
  (`display_service.cpp:3505-3517`, verified). This matches the client reason.
- **Contradicted: client comment.** `partial.py:86-89` says the firmware allows partial only when
  MONO. The firmware tests bits-per-pixel = 1 (`display_service.cpp:2337`, verified).

0x0076 START rules (all verified in `display_service.cpp:2302-2360`):

1. Payload under 17 bytes: NACK 0x06 (stream).
2. Any flag bit other than bit 0 set: NACK 0x05 (flags).
3. old_etag = 0, old_etag not equal to the displayed etag, or new_etag = 0: NACK 0x01. The spec
   does not list the zero checks (S1 `opendisplay_protocol.h:573-574`).
4. Bits per pixel not 1, or the controller path active: NACK 0x07 (unsupported). A 4-gray
   configuration is refused.
5. Rectangle empty or outside the configured size: NACK 0x03.
6. x or width not a multiple of 8: NACK 0x04 (matches spec).

Every NACK clears the displayed etag (`display_service.cpp:3553-3560`, verified; matches S1 lines 571-572).

Stream size: the partial stream is the old plane then the new plane, 2 times the plane size. END
refuses any other size (`display_service.cpp:2361-2362, 2480, 3405, 3524`, verified).

Etag chain: a partial needs a previous frame with a non-zero etag. A full frame without an etag
clears the displayed etag (`display_service.cpp:2492, 2596-2597`, verified). This is the only
"full frame before partial" rule in the 2.x code.

The 800x480 mono partial is not refused by type. It gets the custom LUT (section 4.2).
`display_service.cpp:374` only controls the power-off discharge skip, not partial
(verified).

### 4.4 Refresh duration and timing constants

| Item | Value | Source | Status | Class |
|---|---|---|---|---|
| `waitforrefresh` loop bound | `timeout * 100` iterations, each `delay(10)` plus the busy check. All callers pass 60. | `display_service.cpp:919-937` | verified (loop); the 126 s total is a comment | timeout |
| Refresh wait, minimum | 60 s at timeout 60 (from the loop bound, not measured) | derived from the loop | verified (derived) | timeout |
| "Refresh took" log | `i / 100` seconds | `display_service.cpp:937` | verified | refresh duration (log) |
| Client refresh timeout | 90 s | `py-opendisplay/src/opendisplay/device/upload.py:163` | verified (client) | timeout |
| Boot probe timeout | 2000 ms | `display_service.cpp:281` | verified | timeout |
| Post-sleep bleed | 200 ms, skipped on one type | `display_service.cpp:371, 411` | verified | power sequence |
| Keep-alive cap | 30 s | `display_service.h:16`, `display_service.cpp:337` | verified | timeout |
| Transfer watchdog | 900000 ms from START | `display_service.cpp:676, 719, 727` | verified | timeout |
| Delay before blocking refresh | 20 ms | `display_service.cpp:2555` | verified | settle |
| Delay after init sequence | 200 ms | `display_service.cpp:274` | verified | settle |
| Controller probe | reset 20 ms, then 10 ms; busy wait 500 ms, poll 5 ms | `panel_ssd2677.cpp:115-138` | verified | settle and timeout |
| Controller delay after init | 10 ms | `panel_ssd2677.cpp:267` | verified | settle |
| Rail on | 800 ms, then 100 or 200 ms | `main.cpp:1395-1432` | verified | power sequence |

No measured refresh duration is in the clones. The `bbepWaitBusy` limit is set in the library,
which is not in the 2.x clone. The comment "~240 s worst case" (`display_service.cpp:267`) is
**unverified**.

### 4.5 Full-frame and incomplete-frame rules

| Rule | Source | Status |
|---|---|---|
| START 0x0070: compressed size must equal the computed total | `display_service.cpp:2280-2285` | verified |
| DATA 0x0071: extra bytes are cut off without error. At full count, it auto-ends with FULL. | `display_service.cpp:2440-2457` | verified |
| END 0x0072, partial session: wrong size or bad flush gives NACK 0x06 and clears the etag | `display_service.cpp:2471-2483` | verified |
| END 0x0072, compressed full frame: bad flush gives NACK | `display_service.cpp:2513-2518` | verified |
| END 0x0072, gray or bitplane: byte count must equal total | `display_service.cpp:2520-2530` | verified |
| END 0x0072, uncompressed mono full frame: no byte count check | `display_service.cpp:2503-2504, 2511-2530` | **contradicted**: spec says NACK on missing bytes (S1 `opendisplay_protocol.h:527-528`). The pipe END does check (`display_service.cpp:3157`). |
| END 0x0082, full frame: hole or short bytes give NACK | `display_service.cpp:3156-3167` | verified; matches S1 `opendisplay_protocol.h:648-649` |
| Refresh gate: bytes differ from expected, client receives `[0x00][0x74]` | `display_service.cpp:2495-2499, 3524` | verified |

**Note.** The 800x480 skip at `display_service.cpp:379` is a power-off step, not a frame rule. It
skips the discharge sequence on one panel class (verified). The "two white fills skipped" note in
`Firmware/docs/epd-panel-power-session.md:151-154` is an unverified doc claim about a full-panel
partial. The code path that skips the fills is `display_service.cpp:3505-3517` (verified).

### 4.6 Controller chips

Named in the code: UC81xx family (type table in the 3.x library, `bb_ep.inl:4094-4117`, verified
in the 3.x clone only), SSD1677 and SSD2677 controller families (`panel_ssd2677.h:8-13`,
`display_service.cpp:3423`, verified). The 2.x clone does not name a chip for the mono
UC81xx-class types. Not found in 2.x.

### 4.7 Deep sleep and wake

- Entry guard. `handleDeepSleepCommand` runs `power_mode != 1` first. NACK `[FF][53][02][00]`
  (`device_control.cpp:1010-1015`, verified). Solar is also rejected, since power_mode 3 is solar
  (`include/opendisplay_structs.h:496-498`, verified).
- Disabled. `deep_sleep_time_seconds == 0` gives NACK `[FF][53][01][00]` (`device_control.cpp:1016-1021`,
  verified). An override cannot enable it.
- Payload. Two bytes give a big-endian seconds value. One byte gives a warning and no override. No
  payload means no override (`device_control.cpp:994-1000`, verified).
- Override floor. A non-zero override below 60 s is raised to 60 s (`device_control.cpp:1001-1009`,
  verified, lead checked). **Contradicted** with the spec, which allows 1 to 65535 s
  (S1 `opendisplay_protocol.h:450-451, 475-476`).
- Ceiling. 65535 s (uint16 wire width). No config clamp is found (`config_parser.cpp:398, 769`,
  verified by absence).
- Wake sources armed. Timer (`main.cpp:1255`). Button wake on the chip families in
  `wake_button.cpp:70-219`, unless `sleep_flags` bit 0 disables it (`include/opendisplay_structs.h:513`).
  RTC alarm when a PCF8563 sensor and a MOSFET latch are configured (`main.cpp:1260-1273`).
- Touch is not a wake source. Touch reset and enable pins are held low (`touch_input.cpp:363-377`, verified).
- Before sleep, the panel is put to sleep and powered off (`display_service.cpp:393-413`,
  `main.cpp:1232`, verified).
- On wake, the firmware runs setup again. It reads the wake cause, reloads the config, and skips
  display init (`main.cpp:151-158, 259-269, 289-293`, verified).
- Post-wake window. A button wake holds 120 s by default (`main.cpp:312-319`). A timer wake holds
  for the advertising window, which is `sleep_timeout_ms` or 10 s (`main.cpp:893-909`, verified).
- Power-off (0x0052). With a D-FF latch, the firmware cuts the rail and wakes only on a button.
  With a MOSFET latch, the firmware also cuts the rail and parks in deep sleep
  (`device_control.cpp:1043-1052`, `power_latch.cpp:85-106`, verified).
  **Contradicted** with the spec, which says D-FF only (S1 `opendisplay_protocol.h:423, 431-432`).
  The hardware re-latch behaviour is **unverified**.

Deep sleep and the 0x0053 NACK rules differ from the spec in one more place. The spec says
`[0xFE][0x53]` for auth required (S1 `opendisplay_protocol.h:465`). The code sends
`[0x00][0x53][0xFE]` (`communication.cpp:747`, verified, lead checked). Contradicted.

### 4.8 LED flash limits

| Item | Value | Source | Status |
|---|---|---|---|
| LED instances | up to 4 (`led_count`) | `config_parser.cpp:420-434` | verified; spec `opendisplay_structs.h:760` agrees |
| Concurrency | one sequence at a time. A new activate stops the old one. | `device_control.cpp:310-335, 580` | verified |
| Stages | 3 stages. Each has a colour, a loop count (4 bits), a loop delay (4 bits), and an inter-loop delay (8 bits). Group repeats (8 bits). | `device_control.cpp:383-408`; `include/opendisplay_structs.h:1153-1167` | verified |
| Time unit | 100 ms per tick | `device_control.cpp:293` | verified |
| Loop delay | 0 to 15 ticks (0 to 1500 ms). 0 gives a 1 ms step. | `device_control.cpp:393-395, 460-465` | verified |
| Inter-loop delay | 0 to 255 ticks (0 to 25500 ms) | `device_control.cpp:399-401, 450-452` | verified |
| Loop count | 0 to 15 per stage | `device_control.cpp:396-398` | verified |
| Group repeats | `grouprepeats = group_repeats + 1` (`device_control.cpp:402`). Wire 254 gives 255 groups. Wire 255 gives 0 groups. | `device_control.cpp:402, 437` | verified (lead checked) |
| Brightness | high nibble + 1 (1 to 16), as a software PWM burst of 7 x 100 us per flash, blocking | `device_control.cpp:389, 759-787` | verified |
| Colour | R bits 7-5, G bits 4-2, B bits 1-0. Pins for LEDs 1 to 3 only. LED 4 is only switched off. | `device_control.cpp:750-758, 354-356` | verified |
| Activate NACKs | `[FF][73][01][00]` for short payload. `[FF][73][02][00]` for an instance out of range. | `device_control.cpp:556-566` | verified |
| Short pattern | payload under 13 bytes: the stored pattern is reused, no NACK | `device_control.cpp:569-571` | **contradicted**: spec says NACK on a bad config (S1 `opendisplay_protocol.h:539, 541`) |
| Stop NACK | `[FF][75][02][00]` only when another instance is active. An idle instance gets ACK. | `device_control.cpp:600-608` | **contradicted**: spec says NACK on a bad instance (S1 `opendisplay_protocol.h:552`) |

Derived upper bound for a finite pattern (arithmetic only, not run): about 36.7e6 ms, or about
10.2 h, from 254 groups of 3 stages.

### 4.9 SHT40 report path

| Item | Value | Source | Status |
|---|---|---|---|
| I2C address | configured, or 0x44 when 0 or 0xFF. Tries 0x44, then 0x45. | `sensor_sht40.cpp:33-39, 127-154` | verified |
| Measure command | 0xFD (high precision) | `sensor_sht40.cpp:14, 73` | verified |
| Soft reset | 0x94, then 2 ms wait | `sensor_sht40.cpp:15, 215-229` | verified |
| Wait and read | 12 ms, then 6 bytes | `sensor_sht40.cpp:16, 79-86` | verified |
| CRC | CRC-8, polynomial 0x31, init 0xFF. Both words checked. | `sensor_sht40.cpp:18-31, 91-102` | verified |
| Conversion | T = -45 + 175 x raw / 65535. RH = -6 + 125 x raw / 65535, clamped 0 to 100. | `sensor_sht40.cpp:103-114` | verified |
| MSD packing | 3 bytes, little-endian. Temperature in 0.1 C with offset 400, RH in 0.1 %, 10 bits each. | `sensor_sht40.cpp:184-209` | verified |
| Fourth byte | zeroed when `start + 3 < 11`. Can overwrite another slot. | `sensor_sht40.cpp:179-181, 210-212` | verified; not in spec |
| Invalid | `FF FF FF` on read failure | `sensor_sht40.cpp:175-182, 269` | verified |
| Start byte | 0 or 0xFF gives 7. Skipped if above 8. | `sensor_sht40.cpp:41-47, 255-258` | verified |
| Sample interval | 30 s TTL. Every wake samples (statics reset). | `sensor_sht40.cpp:239-249`; `display_service.cpp:1884-1887` | verified |
| Update triggers | setup, config change, BLE connect, button and touch events, idle tick (60 s on ESP32) | `main.cpp:279, 294, 395, 949-957, 1016` | verified |
| Destination | MSD dynamic bytes, and the 0x0044 READ_MSD reply | `display_service.cpp:1917-1922, 1943`; `communication.cpp:428-437` | verified |
| Config | sensor TLV 0x23, 30-byte `SensorData`. sensor_type 4 = SHT40. | `config_parser.cpp:436-449`; `include/opendisplay_structs.h:821-829` | verified |

The spec says the MSD temperature is "21 bits: 0.1 C, 0.1 % RH" (S2 `opendisplay_structs.h:785`).
The code layout is consistent with that claim (verified). The spec does not give the CRC, command
bytes, or sample interval (not found in S1 or S2).

### 4.10 Button reporting in advertisements

The MSD is 16 bytes: company ID (bytes 0-1), dynamic area (bytes 2-12), chip temperature (byte 13),
battery low (byte 14), status (byte 15). Cites: `display_service.cpp:1911-1922`,
`include/opendisplay_structs.h:1284-1291`, S2 `opendisplay_structs.h:1255-1262` (verified).

- Button byte: at MSD offset `2 + button_data_byte_index`. Bits 0-2 are button_id, bits 3-6 are
  press_count, bit 7 is state (`device_control.cpp:668-671`, verified). The spec gives only the
  index field (S2 `opendisplay_structs.h:880`). The bit layout is **not found** in the spec.
- Index range: 0 to 10 valid (`device_control.cpp:664, 857`, verified).
- Trigger: event-driven. The change interrupt sets the press count and flag. The event processor
  publishes, boosts advertising for 3000 ms, and updates the MSD
  (`device_control.cpp:791-806, 663-674, 702-731`, verified).
- Press count: 4 bits, incremented per press, cleared at init (`device_control.cpp:803, 930`, verified).
- Touch block: 5 bytes at `touch_data_start_byte`. Byte 0 holds the contact count (low nibble) and
  touch id (high nibble). Then x and y as u16 little-endian (`touch_input.cpp:805-823`, verified).
  The spec gives the 5-byte block size and the maximum start byte (S2 `opendisplay_structs.h:972`),
  but not the byte layout.
- Wake state: the MSD has no wake-cause field (`display_service.cpp:1904-1908`, verified).
- **Contradicted:** status bit 1. The firmware header says "reboot or live config write". The
  spec says "device rebooted since last read". The code sets it on config write (`main.cpp:394`).
- **Contradicted:** chip temperature. Both headers say "signed degrees C, firmware-defined
  offset". The code sends `(T + 40) * 2`, clamped 0 to 255 (`display_service.cpp:1899-1902`).
  The scale and offset are not in the headers.

## 5. Question 3: buzzer (0x0077)

All rows are from the 2.x firmware (S3) unless marked. The handler is
`Firmware/src/buzzer_control.cpp:279`. The dispatcher is `communication.cpp:881-883`.

### 5.1 Payload layout

Bytes after the 2-byte big-endian opcode, in order (all 1-byte fields, verified):

| Offset | Field | Rule | Source |
|---|---|---|---|
| 0 | instance | index into `passive_buzzers[]` | `buzzer_control.cpp:285-291` |
| 1 | outer_repeats | 0 becomes 1 | `buzzer_control.cpp:298-301` |
| 2 | pattern_count | 0 gives NACK 0x04 | `buzzer_control.cpp:302-307` |
| 3 onward | patterns | each is nsteps (1 byte), then nsteps times [freq_idx][dur_unit] | `buzzer_control.cpp:309-324, 176-178` |

Total length rule: `3 + sum(1 + 2 * nsteps)` must equal the payload length (`buzzer_control.cpp:325`,
verified). The spec layout matches (S1 `opendisplay_protocol.h:581-589`), and so do the two buzzer
docs (`Firmware/docs/buzzer-protocol.md:87-106`, `S10 BUZZER_MUSIC_PROTOCOL_REFERENCE.md:112-152`).

Handler checks, in order: length under 3 gives NACK 0x01. Bad instance gives 0x02. Drive pin 0xFF
gives 0x03. Pattern count 0 gives 0x04. Truncated pattern or trailing bytes give 0x05 or 0x06.
Length above 256 gives 0x05 (`buzzer_control.cpp:280-334`, verified). `freq_idx` and `dur_unit`
values are not checked.

### 5.2 Frequency index table

- Formula: `table[idx] = round(100 * 13.75 * 2^(idx/24))` in centi-Hz (`buzzer_control.cpp:19-26`,
  verified). An awk check of all 256 entries against the formula found 0 mismatches (agent-run).
- Index 0 is rest. The enable pin stays on. No tone plays (`buzzer_control.cpp:28, 192-202`, verified).
- Indices 1 to 255 are tones (`buzzer_control.cpp:27-60`). Index 1 is 14.15 Hz. Index 120 is 440.00 Hz.
  Index 255 is 21714.33 Hz.
- Playable window: index 117 (403.48 Hz) to 234 (11839.82 Hz). Limits are 40000 and 1200000
  centi-Hz (`buzzer_control.cpp:13-14, 65-78`, verified).
- Out-of-window indices fold by octaves: add 24 while below 117, subtract 24 while above 234
  (`buzzer_control.cpp:82-97`, verified). Index 255 becomes 231 (10857.16 Hz).

The full 256-entry table is in the 2.x source at `buzzer_control.cpp:28-59` (verified).

Doc conflict. The fix-plan doc says the Python `hz_to_index` uses the old linear map
(`S10 buzzer-hz-index-fix-plan.md:12-17`). **Contradicted:** the Python code already uses the
quarter-tone formula (`py-opendisplay/src/opendisplay/models/buzzer_activate.py:26-45`, verified).

### 5.3 Duration

- Unit: 5 ms per `dur_unit` (`buzzer_control.cpp:15, 181`, verified).
- Minimum: 0 gives 0 ms. The step is skipped. The smallest sounding step is 5 ms.
- Maximum per step: 255 units, or 1275 ms (`buzzer_control.cpp:181`, verified; a u8 value).
- Total cap: 30000 ms (`buzzer_control.cpp:17`, lead checked). Playback stops at the cap. There is
  no response for the cut.
- Gap between patterns: 20 ms. No gap between repeats (`buzzer_control.cpp:16, 207-211`, verified).
- **Contradicted:** comments at `buzzer_control.cpp:145, 167` say "5 s". The constant is 30000 ms.

### 5.4 Maximum patterns and steps

- Patterns: the field is a u8, so the field allows 255. The byte cap limits it first.
  With 0-step patterns, each pattern is 1 byte, so at most 253 patterns fit in 256 bytes
  (`buzzer_control.cpp:302`, verified arithmetic).
- Steps per pattern: a u8, so 255 (`buzzer_control.cpp:316`, verified). The byte cap is the limit.
- Byte cap: `melody[256]`, and length above 256 gives NACK 0x05 (`buzzer_control.cpp:132, 330-334`, verified).
- Single pattern at 256 bytes: 126 steps (verified arithmetic). This needs a 256-byte frame.
- **Contradicted:** the Python code and the design doc say 120 steps (`py-opendisplay/.../buzzer_activate.py:21, 290-291`,
  `S10 buzzer-melody-notation-design.md:67-72, 284`). 120 steps need a 246-byte frame, which is over the
  244-byte nRF write limit. The design doc's `(244 - 4) / 2` leaves out the 2-byte opcode.

### 5.5 Repeat rules

- `outer_repeats` is the whole-melody repeat count (`buzzer_control.cpp:298`, verified).
- 0 means 1 (`buzzer_control.cpp:299-301`).
- There is no inner repeat count. A pattern has only `nsteps` and the steps (`buzzer_control.cpp:309-324`).
- Each repeat plays all patterns in order, with a 20 ms gap between patterns (`buzzer_control.cpp:207-223`).
- Infinite repeat is not possible. The maximum is 255 repeats, and the 30 s cap also applies
  (`buzzer_control.cpp:168-171, 214-218`, verified).

### 5.6 Duty cycle

- Source: `BuzzerConfig.duty_percent`. One value for the whole config. Not per tone
  (`include/opendisplay_structs.h:1026`, `buzzer_control.cpp:195-196, 378, 382, 409`, verified).
- Default: 0 or above 100 becomes 50 (`buzzer_hw.cpp:26-28, 114-116, 157-159`, verified).
- nRF: `val = top * duty / 100`, minimum 1, and `top - 1` if `val >= top` (`buzzer_hw.cpp:64-71`, verified).
- ESP32: 10-bit. `duty = 1023 * duty_percent / 100`, minimum 1, no upper clamp
  (`buzzer_hw.cpp:99-100, 131-135, 164-168`, verified).
- **Contradicted:** the protocol reference says "clamped to [1, top-1]" and an on-time in microseconds
  (`S10 BUZZER_MUSIC_PROTOCOL_REFERENCE.md:703`, `Firmware/docs/buzzer-protocol.md:146-147`). The
  ESP32 path has no `top - 1` clamp. Units are counter ticks.
- nRF output polarity: **unverified**. The Adafruit PWM source is not in the clone.

### 5.7 Waveform

- nRF: hardware PWM (`buzzer_hw.cpp:57-71`, verified).
- ESP32, core 3.x: `ledcAttach(pin, freq_hz, 10)` (`buzzer_hw.cpp:127-135`, verified).
- ESP32, core 2.x: `ledcSetup` and `ledcAttachPin` on channel 7 (`buzzer_hw.cpp:151, 161-168`, verified).
- Stop: remove the PWM, then drive the pin low (`buzzer_hw.cpp:75-86, 139-147, 172-180`, verified).
- Result: a fixed-frequency square wave at a fixed duty. One tone at a time.
- **Not found:** DAC, I2S, PCM, or sampled playback. Searched `Firmware/src` and `Firmware/include` for
  `dacWrite`, `dac`, `i2s`, `tone(`, `analogWrite`, `pcm`, `sample`, `ledcWriteTone`, `ledcWriteNote`,
  `rtttl`. No buzzer hits. `delayMicroseconds` is not used in the buzzer files.

### 5.8 Bad payload

Each NACK has the form `[FF][77][code][00]`:

| Rejection | Code | Source |
|---|---|---|
| Length under 3 | 0x01 | `buzzer_control.cpp:281` |
| Bad instance | 0x02 | `buzzer_control.cpp:287` |
| Drive pin 0xFF | 0x03 | `buzzer_control.cpp:293` |
| Pattern count 0 | 0x04 | `buzzer_control.cpp:304` |
| Truncated body | 0x05 | `buzzer_control.cpp:312, 319` |
| Trailing bytes | 0x06 | `buzzer_control.cpp:326` |
| Length above 256 | 0x05 | `buzzer_control.cpp:331` |
| Encrypted, no session | `[00][77][FE]` | `communication.cpp:747, 755` |
| Decrypt failed | `[00][77][FF]` | `communication.cpp:812-813` |

- A rejected frame plays nothing and does not stop a playing melody. All checks finish before
  `buzzer_stop_internal` (`buzzer_control.cpp:280-338`, verified).
- Success sends `[00][77][00][00]`, after the first step starts (`buzzer_control.cpp:355-358`, verified).
- **Contradicted:** the spec says the error reply is `[FF][77]` (S1 `opendisplay_protocol.h:583-584`).
  The code sends four bytes with a code. The spec's no-session reply is `[FE][cmd_echo]`
  (`opendisplay_protocol.h:190-191, 220-222`). The code sends `[00][77][FE]`.

### 5.9 Maximum payload size

Spec constants: `BLE_CMD_HEADER_SIZE` 2, `ENCRYPTION_NONCE_SIZE` 16, `ENCRYPTION_TAG_SIZE` 12
(S1 `opendisplay_protocol.h:902-904`, verified). The inner length byte is 1. The envelope overhead is
therefore 31 bytes (2 + 16 + 12 + 1).

- Dispatcher limit: `MAX_COMMAND_SIZE` is 256 bytes (`command_queue.h:66`, `command_queue.cpp:55-59`).
  The plaintext payload is 256 - 2 = 254 bytes at most.
- Plaintext, nRF: the ATT payload is 244 bytes, so the payload is 242 bytes (`structs.h:67-68`,
  `ble_transport_nrf.cpp:30-31`, verified).
- Plaintext, ESP32: the preferred MTU is 256, value 253, so the payload is 251 bytes (`structs.h:57-59, 71-74`,
  verified). A central may settle lower. Long-write behaviour is **not checked**.
- Encrypted, 244-byte frame: 244 - 31 = 213 payload bytes. That is 104 steps
  (`communication.cpp:752, 765-768`, `encryption.cpp:791-796`, verified).
- Encrypted, 253-byte frame: 222 bytes. Encrypted, 256-byte frame: 225 bytes.
- The spec calls 244 the GATT write ceiling (`opendisplay_protocol.h:878`, `PIPE_MAX_FRAME`). It
  calls 253 the usable single-write value (`opendisplay_protocol.h:886`). The buzzer code does not use
  `PIPE_MAX_FRAME`.

Do not size Go buffers from 244 alone. Use the link MTU, and reject encrypted frames over 244 bytes
before the 104-step case.

### 5.10 Melody notation

Summary from the docs (S10 `BUZZER_MUSIC_PROTOCOL_REFERENCE.md`, `buzzer-melody-notation-design.md`):

- Note names: `n<Note><s?><octave><p?>`. Letters A to G. `s` is sharp. `p` is a quarter tone up.
  Octave -1 is `m1`. Octave range -1 to 10. Index = 6 + 24 x octave + 2 x semitone + quarter
  (`firmware/src/buzzer_control.h:6-27`, `S10 buzzer-protocol.md:285-294`, verified as enum only).
- Rest: index 0. Spelled `R` or `REST` in the design.
- Duration: absolute `:ms` (1 to 1275), or relative `/frac` (1, 2, 4, 8, 16, 32), with `.` for x1.5
  and `t` for x2/3 (`notation-design.md:136-139`, unverified in firmware).
- Tempo: BPM, default 120. Whole note = 4 x 60000 / bpm (`notation-design.md:49, 167-169`).
- The design says "not yet implemented" (`notation-design.md:15`). The Python code implements it.

The 2.x firmware does not parse text notation. It accepts only the binary index and `dur_unit`
(`buzzer_control.h:27-92`, verified). Tempo, `/frac`, and `.` are **not found** in firmware.

The Python code (`py-opendisplay/src/opendisplay/models/buzzer_activate.py`, verified):

- Note regex and octave range -1 to 10 match the design (`:18, 75, 91-96`).
- **Contradicted:** the design says `m1` parses. Python rejects `m1` (`:18, 60-61`).
- **Contradicted:** the design says the parser is case-insensitive throughout. Only lowercase `t` is
  accepted (`:23, 110-125`).
- Tempo: any value above 0, with no upper bound (`:276-277`). The design gives a 40 to 400 range.
- Repeats: 1 to 255 (`:278`). One pattern only. `|` raises an error (`:303-304`).
- Step limit: 120 (`:21, 290-291`). See section 5.4.

## 6. Question 4: audio to tones (research only)

Library facts checked by the lead on 2026-11-22 (S11). Module existence was checked on the Go module
proxy (`proxy.golang.org/<module>/@latest`). Licence, archive state and push date come from the GitHub API.

| Need | Module path | Repository | Licence (SPDX) | Latest version (proxy time) | Last push (GitHub) | Archived | Pure Go | Status |
|---|---|---|---|---|---|---|---|---|
| MIDI file parser | `github.com/gomidi/midi/v2` (package `smf` in `v2/smf`) | github.com/gomidi/midi | MIT | v2.3.23 (2026-02-24) | 2026-05-31 | no | Go | verified (module, licence, `smf` directory). Parse API not read. |
| WAV decoder | `github.com/go-audio/wav` | github.com/go-audio/wav | Apache-2.0 | v1.1.0 (2022-05-22) | 2024-10-28 | **yes** | Go | verified (archived flag). Usable, but unmaintained. |
| MP3 decoder | `github.com/hajimehoshi/go-mp3` | github.com/hajimehoshi/go-mp3 | Apache-2.0 | v0.3.4 (2022-11-02) | 2023-04-02 | **yes** | Go | verified (archived flag). Unmaintained. |
| MP3 decoder (alternative) | `github.com/tosone/minimp3` | github.com/tosone/minimp3 | MIT | v1.1.0 (2026-10-06) | 2026-10-10 | no | **cgo** (`decode.go` imports `C`, verified by code search) | verified. A C build step is needed. |
| Pitch detector (YIN) | `github.com/xeonel2/yingo` | github.com/xeonel2/yingo | **none** (API returns no licence) | pseudo-version v0.0.0-20160422163436 (2016-04-22); no tags | 2016-04-22 | no | Go | verified. `yingo.go` implements YIN (`yinDiff`, `yinCMND`, `yinAbsThresh`, `GetPitch`). No licence, so reuse needs the author's permission. Unmaintained. |

Search results for other pitch detectors (`gh search repos "pitch detection language:go"`) gave only
application code, not libraries. No other maintained YIN library was found. Search terms: "yin pitch
language:go", "pitch detection language:go".

Effort to write YIN in the standard library: an estimate, not a sourced claim. YIN needs a difference
function, a cumulative mean normalisation, and a threshold search. A few hundred lines of Go is a
reasonable guess. The estimate has not been tested.

Limits that the buzzer imposes on the mapping (verified, from section 5):

- Playable tones: index 117 to 234, which is 403.48 Hz to 11839.82 Hz. Out-of-window pitches fold by
  octaves.
- Minimum sounding step: 5 ms (`dur_unit` 1).
- Maximum step: 1275 ms (`dur_unit` 255).
- Total cap: 30000 ms.
- Maximum command length: 256 bytes on the wire. Usable payload is 213 bytes when encrypted with a
  244-byte frame, which is 104 steps.
- Square wave only. A PCM or sampled source has to be reduced to one tone per step.

## 7. Question 5: known issues (upstream trackers)

Read with `gh` on 2026-11-22 (S9). Each row was verified by reading the issue body or comments.

Version label: 2.x means the issue names 2.x behaviour. "unclear" means no firmware version is given.

| Repo | No. | State | Updated | Version | Topic | Summary | URL |
|---|---|---|---|---|---|---|---|
| Firmware | 188 | open | 2026-11-20 | unclear | BLE upload | USB log writes add about 4 s per line to BLE image uploads when a host is attached but not reading | https://github.com/OpenDisplay/Firmware/issues/188 |
| Firmware | 174 | open | 2026-10-27 | unclear | BLE upload | nRF52840 board drops its BLE link at the image upload page, then is not discoverable | https://github.com/OpenDisplay/Firmware/issues/174 |
| Firmware | 93 | open | 2026-07-08 | unclear | BLE upload | GRAY16 direct-write size is computed as 1 bpp, but clients send 4 bpp | https://github.com/OpenDisplay/Firmware/issues/93 |
| Firmware | 37 | closed | 2026-07-07 | 1.x | BLE upload | upload stalls at start on a 7.5 inch panel and Home Assistant times out (names FW 1.70) | https://github.com/OpenDisplay/Firmware/issues/37 |
| Firmware_Unified | 104 | open | 2026-11-18 | 3.x | BLE upload | upload aborts when the BLE link drops through an ESPHome proxy; restart must begin at offset 0 | https://github.com/OpenDisplay/Firmware_Unified/issues/104 |
| py-opendisplay | 5 | closed | 2025-12-30 | unclear | BLE upload | compressed direct write fails for some images; workaround is compress=False | https://github.com/OpenDisplay/py-opendisplay/issues/5 |
| py-opendisplay | 130 | open | 2026-07-14 | 2.x | BLE upload | proposes an HA trigger on deep-sleep wake; says FW 2.10 logs too much to finish in the 40 s window | https://github.com/OpenDisplay/py-opendisplay/issues/130 |
| Firmware | 80 | closed | 2026-07-25 | 2.x | partial refresh | partial update on a 4.26 inch panel (fw 2.0) white-fills content outside the rectangle | https://github.com/OpenDisplay/Firmware/issues/80 |
| py-opendisplay | 169 | closed | 2026-11-13 | unclear | partial refresh | align_rect can return a rectangle the firmware rejects when the panel width is not a multiple of 8 | https://github.com/OpenDisplay/py-opendisplay/issues/169 |
| Firmware | 168 | open | 2026-10-28 | unclear | deep sleep (buzzer term in a comment) | one device drains its battery in deep sleep; a later comment proposes sleeping the buzzer and SD card too | https://github.com/OpenDisplay/Firmware/issues/168 |
| Firmware | 92 | closed | 2026-08-26 | 2.x | deep sleep | periodic deep-sleep wake-ups advertise but never accept a connection, so scheduled uploads fail (fw 2.1) | https://github.com/OpenDisplay/Firmware/issues/92 |
| Firmware | 91 | closed | 2026-08-07 | 2.x | deep sleep | on fw 2.1 the buttons no longer wake the device from deep sleep or change the press counter | https://github.com/OpenDisplay/Firmware/issues/91 |
| Firmware | 42 | open | 2026-07-31 | 1.x | deep sleep | wake interval runs about 10 s per hour early on one board (names FW 1.71) | https://github.com/OpenDisplay/Firmware/issues/42 |
| Firmware | 36 | closed | 2026-07-20 | unclear | deep sleep | an ESP32-S3 device wakes once after power-on, then stops waking until power is cycled | https://github.com/OpenDisplay/Firmware/issues/36 |
| Firmware | 169 | open | 2026-11-22 | 3.x | deep sleep; encryption | 3.0 wishlist asks for better deep sleep coordination and a nonce-reuse fix | https://github.com/OpenDisplay/Firmware/issues/169 |
| opendisplay-protocol | 15 | open | 2026-11-11 | 2.x | deep sleep | proposes wake cause and seconds-until-sleep in the advertisement of sleepy devices (cites FW 2.27.1) | https://github.com/OpenDisplay/opendisplay-protocol/issues/15 |
| py-opendisplay | 159 | closed | 2026-09-25 | 2.x | deep sleep | `deep_sleep()` sends 0x0052, which latch-less boards NACK; protocol 2.x moved host deep sleep to 0x0053 | https://github.com/OpenDisplay/py-opendisplay/issues/159 |
| py-opendisplay | 141 | closed | 2026-11-14 | unclear | encryption | with encryption on, reconnecting after a deep sleep fails mutual authentication | https://github.com/OpenDisplay/py-opendisplay/issues/141 |
| Firmware | 162 | closed | 2026-10-11 | unclear | other (BLE starvation) | log writes block when a USB host is attached but not reading, which starves BLE command responses | https://github.com/OpenDisplay/Firmware/issues/162 |
| Firmware | 116 | closed | 2026-10-11 | 2.x | other | a device on fw 2.20 stops responding and stops refreshing after 8 to 10 hours; a power cycle restores it | https://github.com/OpenDisplay/Firmware/issues/116 |
| Firmware_Silabs | 4 | closed | 2026-06-27 | 2.x | other | Toolbox connects to a tag (v2.0 files), but Home Assistant pairing stalls at Submit | https://github.com/OpenDisplay/Firmware_Silabs/issues/4 |

Topic coverage: buzzer has no issue whose topic is the buzzer (only the Firmware 168 comment). No
issue has encryption as its topic apart from py-opendisplay 141. Search terms `AES`, `CCM` and `key`
returned nothing relevant. Full comment threads on most rows were not read, so the list may be
incomplete.

Note: the report's Firmware 168 row title describes a board. The summary here is kept generic.

## 8. Contradictions register

| No. | Topic | Source A | Source B | Code does |
|---|---|---|---|---|
| C1 | 0x0072 refresh byte | S1 `opendisplay_protocol.h:521-522` (0=FULL, 1=FAST/PARTIAL) | S3 `display_service.cpp:2487-2489, 2532-2533` | 1 = FAST. Partial needs absent or other byte. |
| C2 | 0x0072 missing bytes, uncompressed mono | S1 `opendisplay_protocol.h:527-528` (NACK) | S3 `display_service.cpp:2503-2504` (no check) | No check. Refreshes. |
| C3 | 0x0053 override floor | S1 `opendisplay_protocol.h:450-451, 475-476` (1 to 65535 s) | S3 `device_control.cpp:1001-1009` (60 s floor) | Floors at 60 s. |
| C4 | 0x0052 power-off latch type | S1 `opendisplay_protocol.h:423, 431-432` (D-FF only) | S3 `device_control.cpp:1043-1070` | Also MOSFET path. |
| C5 | LED group repeat 255 | S2 `opendisplay_structs.h:1135` (255 = forever) | S3 `device_control.cpp:402` (255 wraps to 0 groups) | No flash. |
| C6 | LED short pattern | S1 `opendisplay_protocol.h:539, 541` (NACK) | S3 `device_control.cpp:569-571` | Reuses stored pattern, no NACK. |
| C7 | LED stop bad instance | S1 `opendisplay_protocol.h:552` (NACK) | S3 `device_control.cpp:600-608` | NACK only if active on another instance. |
| C8 | Auth-required reply | S1 `opendisplay_protocol.h:190-191, 465` (`[FE][cmd]`) | S3 `communication.cpp:747` (`[00][cmd][FE]`) | `[00][cmd][FE]` for every gated command. |
| C9 | 0x0044 plaintext | S1 `opendisplay_protocol.h:361` (plaintext on Silabs only) | S5 `od_dispatch.c:145` (plaintext on all 3.x targets). S3 answers after the gate (`communication.cpp:848`). | Gated in 2.x. |
| C10 | 0x0053 opcode in nRF comment | S5 `od_cmd_device.c:158` (says py sends 0x0052) | S7 `commands.py:48`, S8 `protocol/protocol.go:33` (0x0053) | 0x0053. |
| C11 | Buzzer error reply | S1 `opendisplay_protocol.h:583-584` (`[FF][77]`) | S3 `buzzer_control.cpp:281` (four bytes with code) | Four bytes. |
| C12 | Buzzer no-session reply | S1 `opendisplay_protocol.h:190-191` (`[FE][cmd]`) | S3 `communication.cpp:747` | `[00][77][FE]`. |
| C13 | Buzzer duty clamp | S10 `BUZZER_MUSIC_PROTOCOL_REFERENCE.md:703` (clamp to [1, top-1]) | S3 `buzzer_hw.cpp:99-100` | No clamp on ESP32. |
| C14 | Buzzer total cap comment | S3 `buzzer_control.cpp:145, 167` ("5 s") | S3 `buzzer_control.cpp:17` (30000 ms) | 30 s. |
| C15 | Buzzer step limit | S7 `buzzer_activate.py:21` and S10 design (120 steps) | S3 byte cap (126 at 256 B, 104 encrypted at 244 B) | Byte cap. |
| C16 | Hz index in Python | S10 `buzzer-hz-index-fix-plan.md:12-17` (linear) | S7 `buzzer_activate.py:26-45` (quarter tone) | Quarter tone. |
| C17 | Partial rule in client | S7 `partial.py:86-89` (only when MONO) | S3 `display_service.cpp:2337` (bpp = 1) | bpp = 1. |
| C18 | Refresh loop total | S3 `display_service.cpp:921-923` comment (about 126 s) | S7 `upload.py:163` (90 s client timeout) | Loop bound = timeout x 100 iterations. |
| C19 | MSD status bit 1 | S5 header comment (reboot or live config write) | S2 `opendisplay_structs.h:1243` (rebooted since read) | Set on config write (`main.cpp:394`). |
| C20 | MSD chip temperature | S2 `opendisplay_structs.h:1258` (firmware-defined offset) | S3 `display_service.cpp:1899-1902` | `(T+40)*2`, unsigned. |
| C21 | Config type 0x2A | S1 comments (not listed, `opendisplay_protocol.h:272-279`) | S3 `config_parser.cpp:691-693` (unknown type stops parsing) | NFC type not parsed on 2.x. |

## 9. Not verified and not found

Not verified:

- All vendor and board facts. These are in the private file. They are unverified because the
  vendor domains were blocked.
- Refresh durations in seconds. The library source is not in the 2.x clone.
- Nordic deep-sleep silence (`od_cmd_device.c` comment only).
- Nordic PWM output polarity.
- ESP32 long-write limits for the buzzer payload.
- The Go handling of 0x0044 and 0x0046 plaintext replies (inferred from a comment).
- Hardware re-latch behaviour for D-FF power-off.
- SDK facts: bootloader RTC behaviour, wake-capable pin tables.
- Protocol version 2.27.1 (appears only in an issue body).

Not found (places searched):

- 2.x handler for 0x0046 and 0x0085: `Firmware/src`, `include`, `lib`, `variants`, `tests`.
- 2.x numeric refresh constants: `Firmware/src`, `include`, `lib`, `docs`, `boards`, `variants`, `platformio.ini`.
- 2.x read of `partial_update_support` in the handlers: `Firmware/src`, `include`, `docs`, `tools`, `tests`, `scripts`.
- Config clamp on `deep_sleep_time_seconds`: `Firmware/src/config_parser.cpp` and `src/*.cpp`.
- Spec bit layout of the button byte and the touch block: S1, S2, and the protocol `docs/`.
- Spec SHT40 command bytes, CRC, formulas, and sample interval: S1, S2.
- Buzzer DAC, I2S, PCM, or sample playback: `Firmware/src`, `include`.
- Buzzer tempo, `/frac`, or `.` in firmware: `Firmware/src`, `include`, `Firmware/docs/buzzer-protocol.md`.
- py-opendisplay LED stop function: `py-opendisplay/src`.
- Controller chip name for the 2.x mono EP75-class types: `Firmware/src`, `include`, `docs`.

Skipped:

- Full comment threads on most issues (section 7).
- The Firmware 2.x and 3.x handler bodies. Only definitions and dispatch lines were read.
- The 3.x Silabs, nRF and Telink implementations beyond the hook lines.

## 10. Audio to tones feasibility

Summary of the mapping (derived from sections 5 and 6, arithmetic checked by the lead):

- Note range: index 117 to 234 maps to 403.48 Hz to 11839.82 Hz. In MIDI note terms, the whole
  semitones inside the window run from MIDI 68 (G#4) to MIDI 126 (F#8). Derived from the frequency
  formula in section 5.2. MIDI 126 is 11839.82 Hz exactly.
- Minimum pitch step: one index is 1/24 octave, which is 50 cents. Pitches between index steps round.
- Minimum duration step: 5 ms. A 30 s audio clip needs at least 6000 steps to keep the 5 ms grid.
- Maximum step: 1275 ms. Longer notes need several steps of the same index.
- Maximum command length: 256 bytes on the wire. Plaintext payload is up to 254 bytes. Encrypted over
  a 244-byte frame, payload is 213 bytes. That is 126 steps in one pattern (plaintext, 256 bytes)
  or 104 steps (encrypted, 244 bytes). Several patterns can share a command, up to 253 patterns when
  each is empty. Derived, not run.
- Total length cap: 30 s of sound per command (section 5.3). Longer tunes need several commands, and
  the firmware does not queue them. Each command replaces the one that plays.
- Chained frames (`buzz`, 2026-11-24): the CLI sends the next frame one send-to-ACK time before the
  frame that plays ends. Measured on the display with a laptop microphone, 154 notes in two frames,
  duty 10%: the second frame started 35 ms and 5 ms late in two runs. The spread is about one BLE
  connection interval (45 ms). A fixed lead would cut note ends in some runs, so the CLI adds none.
- Polyphony: none. One tone at a time. Chords need a separate pass for each voice, which the hardware
  cannot play together.
- Waveform: square wave only (section 5.7). A PCM source can only give pitch and duration.

Feasibility conclusion (derived):

- MIDI file to buzzer: feasible with `gomidi/midi/v2`. Map each note to an index. Split notes into
  5 ms multiples. Drop polyphony by keeping the top voice. Build commands under the 213-byte encrypted
  limit or the 254-byte plaintext limit.
- WAV to tones: feasible in principle, but pitch detection needs YIN. The only YIN library found has
  no licence and no release, so use it only as a reference, or write YIN fresh.
- MP3 to tones: the decoders found are archived (Go) or cgo (`tosone/minimp3`). Decide whether a cgo
  dependency is acceptable for the build.

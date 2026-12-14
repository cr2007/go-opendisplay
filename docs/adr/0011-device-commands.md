# 11. Device commands: buzzer, deep sleep, LED, sensors

- Status: accepted
- Date: 2026-12-04

## Context

The client checks each command against the firmware limits before it sends it. The facts are from firmware 2.27.1 (`src/buzzer_control.cpp`, `src/buzzer_hw.cpp`, `src/command_queue.cpp`, `src/device_control.cpp`, `include/opendisplay_structs.h`) and from py-opendisplay.

## Decision

### Buzzer

1. **Limits.** The firmware plays 400 to 12000 Hz (`buzzer_control.cpp:13-14`), table indexes 117 to 234 (77-78), and moves other notes by octaves (`buzzer_fold_index`). Time counts in 5 ms units of one byte (15), so one note lasts at most 255 x 5 ms. The config keeps 4 buzzers (`config_parser.cpp:493`). The default note is A5, index 144, which the table holds exactly; the firmware plays it for its own button chirp (407).
2. **Frames.** The firmware drops a command above 256 bytes (`command_queue.cpp:55`); the client limit is 244 (`protocol.DefaultMaxFrame`). A frame holds the opcode (2), instance, repeats, pattern count and step count (4), and 2 bytes per step: 104 steps sealed, 119 in plaintext. `payload.BuzzerMelody` takes 120 notes, as py-opendisplay does, so `buzz` parses a longer melody in groups.
3. **30 s per frame.** One play stops after 30 s (17, 168), and a new frame starts the clock again (351). A melody longer than 30 s therefore splits by time too (property P2). A repeat cannot span frames, so a repeated frame above 30 s is an error.
4. **Seamless frames.** The firmware starts a new frame at once and stops the one before (338). The client sends the next frame one send-to-ACK time before the current one ends. Measured gap at the boundary: 5 to 35 ms (`docs/research.md`, buzzer section).
5. **Volume.** The volume is the PWM duty cycle in the config (`BuzzerConfig.duty_percent`, packet 0x29). 0 or more than 100 means 50 (`buzzer_hw.cpp:26-28`), and 50 % is the loudest. The firmware reads the config at start-up, so `Device.SetBuzzerVolume` writes the duty to every buzzer and restarts the display. In `golden` data a Python 0 is an invalid fraction, not "not set".

### Deep sleep

6. **Firmware rules.** The floor for a host override is 60 s (`device_control.cpp:1005-1009`). The firmware raises a timer of 1 to 59 s to 60 s and does not refuse it, and the spec allows it, so `DeepSleep` sends it and its doc says so. The firmware refuses when `power_mode` is not battery or `deep_sleep_time_seconds` is 0 (1010-1021). It stops advertising and sleeps for the override (`main.cpp:1243-1250`). The timer field is 16 bits: a value above 65535 s is an error, not a wrap (`TestDeepSleepRejectsLongTimer`).

### LED and sensors

7. **LED repeats.** Raw `0xFE` is the infinite sentinel of the firmware, so 255 finite repeats would loop forever. `Validate` refuses that value.
8. **Battery.** The SOC tables are (millivolts, percent), from high to low voltage. `VoltageToPercent` rounds half to even, as Python `round()` does.
8b. **Wall clock for the upload sag (2026-12-14).** `BatteryFilter.Add` compares `seen` and `lastUpload` after `Round(0)`. Times from `time.Now` carry a monotonic reading, and `Sub` then uses it; on Linux that clock stops during a suspend (Go `time` package docs: "the monotonic clock may stop if the computer goes to sleep"). After a suspend, a reading hours later in wall time could fall inside `UploadSag` and be skipped. No test in one process can make the two clocks differ, so no test guards this line (reported by stillboard).
9. **Names.** The type names of `info` come from firmware `include/opendisplay_structs.h`.

### Buttons

10. **Button byte.** Bits 0-2 are the button id, bits 3-6 a press count (0 to 15), and bit 7 is set while the button is down (`advert.DecodeButtonEvent`). The device config gives the byte of each input (`BinaryInputs[i].ButtonDataByteIndex`).
11. **Measured on firmware 2.27.1 (stillboard, 2026-12-08).** While a link is held, the display sends no adverts. `ReadMSD` (0x0044) gives the live button byte over the link: polled every 1 s, each press showed within about 1 s. With no link, the advert showed each press within 1 s. The firmware does not debounce: one bounce came 189 ms after a press, so a client needs its own debounce (about 250 ms).
12. **Press tracker (firmware 3.x source, `device_control.cpp`; measured on 2.27.1, 2026-12-10).** The buttons of one binary input share one byte, and the byte shows the button that changed last. A GPIO button has its own count, which the ISR increments on the press edge; the main loop then reads the pin. A quick tap therefore can publish only the release, with the new count: on a live 3-button panel, the pressed advert came 50 to 220 ms before the release, and a scanner can miss it. An ADC ladder has one count for all its buttons, which restarts at 1 after 5 s without a press. At boot all counts are 0 and the byte is 0; a wake from deep sleep publishes a synthetic click with count 1. The loop counter advances on each MSD update, also with no change, and restarts at 0 at boot. tinygo reports the cached properties of BlueZ, so the first report of a scan can hold an old MSD. `advert.PressTracker` follows these rules: it keys the state by byte index; the baseline is the first report that comes twice in a row; a first report of a new id is one press, with or without the pressed bit; a known id gives the count difference; a pressed bit after the release of the same id and count is a press (ADC restart). `PressTrackerFor` reads the input type from the config. For an ADC ladder (type 3) it keeps one count for the byte: a step gives the smaller of the count difference and the new count, because the count restarts at 1 after the pause, and a new id with the same count is a press. `NewPressTracker` takes byte indices only and treats them as GPIO buttons; on a ladder it gave a press of count 15 after the restart, and 2 for one press when another button of the ladder came between. A report equal to one of the last 8 but not the last, or 1 to 4 loop steps behind the last (except the first with a new reboot flag), is stale and changes nothing. A new reboot flag sets the boot state, so the wake click counts. Byte 0 in a later report is a restart that the tracker did not see: the other counts become unknown and no press counts. Ten presses on the live panel showed no bounce, so it has no time debounce. It cannot see more than 15 presses of one button between two reports, a missed press with an ADC restart, the 16th press of id 0 when only its release shows (byte 0), or a stale report 5 or more publishes old that is not among the last 8. A TLA+ model of stillboard found the stale-repeat, cached-baseline and restart faults of the first version.
13. **Firmware version.** The spec allows `shaLen` 0 to 40 (firmware 3.5.0, `shared/protocol/opendisplay_protocol.h:530`). `ParseFirmwareVersion` takes 0 and gives an empty `SHA`. py-opendisplay 8.2.0 refuses 0, so the golden case `0043021b00` is an exception in `TestGoldenFirmwareVersion`. Before, a 3.x display with no SHA failed `FirmwareVersion`, and so `Open` of an unclaimed display and `BeginClaim` failed too (`TestFirmwareVersionEmptySHA`, `TestUnclaimedFirmwareWithoutSHA`).
14. **Refusal codes of LED and buzzer.** The display answers a refused command with `[FF][op][code][00]`. LED (0x73): 1 payload too short, 2 no LED with that number. LED stop (0x75): 2 the pattern runs on another LED (firmware 2.27.1 `src/device_control.cpp:557`, `:563`, `:602`). Buzzer (0x77): 1 too short, 2 no such buzzer, 3 no drive pin, 4 no pattern, 5 pattern cut short or command too long, 6 bytes after the last pattern (`src/buzzer_control.cpp:281-331`); 7 is the BG22 answer, which has no buzzer (firmware 3.5.0 `targets/efr32bg22-slc/od_cmd_silabs.c:253`). `expectACKReasons` turns them into text; an unknown code keeps the form "command 0x0077 refused (0x42)". Before, each was "unexpected reply" (`TestDeviceNACKsHaveReasons`).

## Consequences

- A firmware release can move these limits. Check each one against the new source.

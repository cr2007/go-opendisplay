# 17. Safe repeats, and where twelve common ideas apply

- Status: accepted
- Date: 2026-12-27

## Context

Texts about services often give the same advice: idempotency, rate limits, backoff with jitter, feature flags and more. This project is not a service with many clients. It is one program with one Bluetooth link to one display.

So each idea was compared with the code and the firmware. This record says where an idea helps, and where it only adds code.

## Decision

1. **The program never repeats a finished command by itself.** Only the person knows if a second melody or a second refresh is welcome. The program repeats only these steps:
   - parts of an upload, which have a sequence number, and which the firmware drops when it has them;
   - a read of the config, up to 3 times;
   - the start of an upload, which replaces the first start;
   - CONFIRM of a claim, only when the display asks for the button (ADR 3 item 19).
2. **Can the person run it again?** After a lost link, the answer comes from the firmware source (2.27.1 and 3.4.0, read on 2026-12-27; no command ran on a display):

   | Command | A second run | What it costs |
   |---|---|---|
   | `upload` | safe | One more refresh. A part of an image never shows. When the last reply is lost, the error says that the new image can show (ADR 4 item 4). |
   | `buzz` | safe | The melody starts again. The first one plays on after a lost link. |
   | `volume -set`, `write-config` | safe | The same bytes give the same config. When the last reply is lost, the error says that the display can hold the new config. When only the restart of `volume -set` fails, the error says that the volume is saved. |
   | `write-config` with another key, firmware 2.x | fails until the key file is correct | The CLI warns before the write (ADR 10 item 13). |
   | `reboot`, `sleep` | safe | One more restart. A display that sleeps is not found. |
   | `claim` | safe | One of the three codes. The key is on the disk before CONFIRM (ADR 3 item 11). After a failed claim with `-key-file`, name a new file (ADR 5 item 6). |
   | `rotate-key` | safe | One more rotation. The old key or FILE.new opens the display. |
   | `unclaim` | safe | When the first run arrived, the second one fails, says that the display is unclaimed and names the key file to delete (ADR 3 item 17b). |
   | `raw` | not known | It depends on the frame. Its help says so. |

3. **`reboot` and `sleep` do not prove that the display got them.** The frame goes out with no acknowledgement, and the firmware sends no reply. On a dead link that BlueZ has not noticed yet, the CLI prints "Reboot sent." and nothing happens.
   - An acknowledged write can prove it. The firmware waits 100 ms before the restart, so the answer has time to leave.
   - py-opendisplay 8.16.0 uses an acknowledged write for `reboot`, but it takes a missing answer as normal. So an error at this point can be false.
   - Therefore the code stays as it is until a test on a display shows how often the answer comes.

4. **The twelve ideas.**

   | Idea | Here | Decision |
   |---|---|---|
   | Idempotency | Items 1 and 2 | Applied. |
   | Versioning | Go module version, state file version 1 and 2 (ADR 7 item 8), `serve` version frame (ADR 12), firmware version before a claim | Applied. A new version number only when two formats exist. |
   | Rate limiting | `serve` runs one command at a time. The device lock lets one program use the display. | Applied. No counter and no quota: there is one user. |
   | Tracer bullet | The thinnest path through all parts, on a real display, then more | For the next large port. `migrate` starts as a run that reads and prints, with no write. |
   | Deep module | `ble.Open`, `Device.Update` and `Device.Buzzer` hide the scan, the session, the retry and the state | Applied. New helpers are one call, not a set of steps. |
   | Seam | `Transport`, the fake firmware, `internal/bluezsim` | Applied. No new interface without a second implementation. |
   | Guard clause | Checks first, then the work | Applied. `TestConditionRatchet` and the cognitive complexity ratchet hold it. |
   | Blast radius | A write to the display can break it. `write-config` stops before it deletes packets, and a key goes to the disk before the display takes it. | Applied. |
   | Feature flag | None | Rejected. A release is small, and the display itself says what it can do. |
   | Backoff | Connect: 4 attempts, 250 ms apart, only for three named BlueZ errors. Key file on Windows: 1, 2, 4 ms and so on, for about 2 s (ADR 5 item 8). | Applied at one layer only. |
   | Jitter | None | Rejected. It spreads many clients. There is one. |
   | Property and mutation tests | One property for each bug class (ADR 15 item 5). Mutants of changed lines, read by hand. | Applied. The mutation score is not a goal. |

## Evidence

- Jitter and backoff answer contention between many clients: [AWS](https://aws.amazon.com/blogs/architecture/exponential-backoff-and-jitter/), [Google SRE](https://sre.google/sre-book/addressing-cascading-failures/), which also says to retry at one layer only.
- [bleak-retry-connector](https://github.com/Bluetooth-Devices/bleak-retry-connector/blob/main/src/bleak_retry_connector/__init__.py), a Python Bluetooth library, also stops after 4 attempts and waits 0.1 s or 0.25 s. No jitter was found in it.
- A device can process a repeated message again when the message is idempotent: [RFC 7252](https://www.rfc-editor.org/info/rfc7252/), section 4.5.
- Go tools wait up to 2 s for a Windows file that another program holds: [robustio](https://go.dev/src/cmd/internal/robustio/robustio_flaky.go).
- "Toggles introduce complexity": [Feature Toggles](https://martinfowler.com/articles/feature-toggles.html).
- Google shows at most one mutant for each line and skips the lines that do not matter: [State of Mutation Testing at Google](https://dl.acm.org/doi/epdf/10.1145/3183519.3183521).

## Consequences

- A new command gets a row in the table of item 2, with the firmware lines that prove it.
- A caller of the library that repeats a command uses the same table. The library has no repeat helper (ADR 4 item 6).
- Not checked: the nRF and Silabs parts of the firmware, and a power failure during a config save.

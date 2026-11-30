# TLA+ models

Models of the protocol rules that tests alone check poorly. Each one follows the Go client and the firmware source, with line references in the module header.

| Model | Config | Result |
|---|---|---|
| `Session.tla`: nonce and replay counter | `SessionToday.cfg` | Fails: command 0 and reply 0 share a CCM nonce (firmware finding H4). Go test: `TestCommandAndReplyNoncesDiffer`. |
| | `SessionFix.cfg` | Passes: the client counter starts at 2^63. |
| `Pipe.tla`: pipe selective repeat and chunk join | `Pipe.cfg` | Passes (261,296 states): chunks reach the panel in order, once each; an ACKed chunk is on the device; no fatal NACK. Data frames and ACKs can get lost. |
| | `PipeReorder.cfg` | Fails: an ACK that comes back late by half the sequence space is placed one lap ahead. At real sizes it must be more than 192 chunks late. In a session, `open` drops a late ACK (older counter), so the link is in order. Without a key, Linux keeps the order (`notify` in bluez_linux.go). |
| | `PipeForge.cfg` | Fails: `read` took a plaintext ACK in a session. Go test: `TestPlaintextPipeACKDropped`. Fixed: `read` drops it. |

| `State.tla`: the `-state` file and the display etag | `StateSafety.cfg` | Passes (114,699 states): a partial frame never lands on a wrong base, with other programs, reboots and a stop before the save. Checked live: after `od reboot` the etag is 0 and the next frame goes full. |
| | `State.cfg`, `StateCrash.cfg` | Fail: upload frame A with `-state`, reboot (or stop before the save), upload A again: "No pixel changed. Nothing sent." and the panel keeps the boot screen. Seen on the display (`transmission_modes` 0x19, no clear-on-boot bit). Go tests: `TestUpdateRebootedSendsUnchanged`, `TestStateEmptyDuringSend`. |
| | `StateFlagOnly.cfg` | Fails: the advert reboot flag alone does not cover a stop before the save. |
| | `StateFix.cfg` | Passes (11,673 states): Update sends an unchanged frame in full while the advert reboot flag is set, and the CLI empties the file before a send. Checked live, also through `serve`. |
| | `StateOthers.cfg`, `StateFixOthers.cfg` | Fail (open): after an upload by another program, an unchanged frame sends nothing. Its connect clears the reboot flag, and the display has no command that reports its etag. |

Run with TLC 2.19 (`tla2tools.jar` from the tlaplus v1.7.4 release):

    java -Xmx2g -cp tla2tools.jar tlc2.TLC -deadlock -workers 2 -config SessionFix.cfg Session.tla

`-deadlock` turns off the deadlock check: each model is bounded, so its last state has no next step.

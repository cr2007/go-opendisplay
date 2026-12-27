# TLA+ models

Models of the protocol rules that tests alone check poorly. The header of each module names the Go functions and the firmware functions that it follows. Last compared with the Go code on 2026-12-28 at commit 948aeb9, and with firmware 2.x commit 813dac9 and 3.x commit 66c449b on 2026-12-20. `expected.txt` holds the count of distinct states of each config that passes.

| Model | Config | Result |
|---|---|---|
| `Session.tla`: nonce and replay counter (firmware 2.x) | `SessionToday.cfg` | Fails: command 0 and reply 0 share a CCM nonce (firmware finding H4). This is the client before the fix. Go test: `TestCommandAndReplyNoncesDiffer`. |
| | `SessionReflect.cfg` | Fails: both directions have one key, so the tag of a command that somebody sends back to the client is good, and the client took it as a reply. Go test: `FuzzSessionReflectedCommand`. |
| | `SessionFix.cfg` | Passes: the client counter starts at 2^63, and the client refuses a counter of 2^63 or more, as in `session.go`. |
| `Pipe.tla`: pipe selective repeat and chunk join | `Pipe.cfg` | Passes: chunks reach the panel in order, once each; an ACKed chunk is on the device; no fatal NACK. Data frames and ACKs can get lost, and the client can send each chunk with no ACK again. |
| | `PipeReorder.cfg` | Fails: an ACK that comes back late by half the sequence space is placed one lap ahead. At real sizes it must be more than 192 chunks late. A session refuses a late ACK by its counter: SEC2 drops it, and a 2.x session ends the upload with an error. Without a key, Linux keeps the order (`notify` in bluez_linux.go). On other systems the client relies on the order of the system. |
| | `PipeForge.cfg` | Fails: `read` took a plaintext ACK in a session. Go test: `TestPlaintextPipeACKDropped`. Fixed: `read` drops it. |
| `State.tla`: the `-state` file and the display etag | `StateSafety.cfg` | Passes: a partial frame never lands on a wrong base, with other programs, a second upload on the same file, frames with no END, reboots, a stop before the save and a power loss of the computer, when no refresh times out. Checked live: after `od reboot` the etag is 0 and the next frame goes full. |
| | `StateTimeout.cfg` | Fails: a frame with no etag whose refresh times out leaves the old etag on the display. If the panel did change, the next partial frame lands on a wrong base. Fixed for this library in one session: `Send` gives each frame an etag on a display with partial refresh (`TestUpdateAfterTimedOutSendGoesFull`). Open for a frame of another program. |
| | `StateNoEnd.cfg` | Fails: this library also sends frames with no etag: an uncompressed frame has no END (`-no-compress`, or no zlib on the display). `Device.etagLost` keeps the next partial frame away, but it ends with the process. Upload A with `-state`, upload B with `-no-compress`, no `-state` and a refresh that times out, upload C with `-state`: C lands on B as if it was A. `-verify` does not find it, because the etag matches. |
| | `StateNoEndFix.cfg` | Passes: the client makes the display forget its etag before a frame with no END. After the timeout is too late, because the link can drop first. |
| | `State.cfg`, `StateCrash.cfg` | Fail: upload frame A with `-state`, reboot (or stop before the save), upload A again: "No pixel changed since the last upload. Nothing sent." and the panel keeps the boot screen. Seen on the display (`transmission_modes` 0x19, no clear-on-boot bit). Go tests: `TestUpdateRebootedSendsUnchanged`, `TestStateEmptyDuringSend`. |
| | `StateFlagOnly.cfg` | Fails: the advert reboot flag alone does not cover a stop before the save. |
| | `StateFix.cfg` | Passes: Update sends an unchanged frame in full while the advert reboot flag is set, and the CLI empties the file before a send. Frames with no END and refresh timeouts are in it too. This holds when each connect is an upload that ends before the next one starts, the display does not restart between the scan and the connect, and the computer keeps its power. Checked live, also through `serve`. |
| | `StateScan.cfg` | Fails: the reboot flag comes from the scan. When the display restarts after the scan and before the connect, the connect clears a flag that nobody read. An unchanged frame then sends nothing, and the panel keeps the boot screen. `upload -verify` finds it. |
| | `StatePower.cfg` | Fails: `saveState` does not sync the folder after the rename, so a power loss of the computer can bring an older state file back. Upload A, upload B, power loss, upload A again: nothing is sent, and the panel keeps B. A frame that is not the old one is safe, because the etag differs. |
| | `StatePowerFix.cfg` | Passes: `saveState` syncs the folder, as `SaveKey` does. |
| | `StateVerify.cfg` | Passes: with `upload -verify`, no other event of this model gives a wrong "unchanged", when no refresh of a frame with no etag times out. |
| | `StateFixIdle.cfg` | Fails (open): after a reboot, a command that sends no frame (`info`, `buzz`) connects and clears the reboot flag. An unchanged frame then sends nothing, and the panel keeps the boot screen. `upload -verify` finds it. |
| | `StateFixRace.cfg` | Fails: `upload` read the state file before it connected. When another upload with the same file ran in between, an unchanged frame sent nothing, and the panel kept the other frame. Fixed: it reads the file after the connect, with the device lock (`TestUploadReadsTheStateAfterTheConnect`). |
| | `StateOthers.cfg`, `StateFixOthers.cfg` | Fail (open): after an upload by another program, an unchanged frame sends nothing. Its connect clears the reboot flag, and the display has no command that reports its etag. A screen that firmware 3.x draws by itself has the same effect. `upload -verify` finds it. |
| `Link.tla`: the device lock, the serve socket and its queue, with several processes that can stop at any step | `Link.cfg` | Passes: one user of the display at a time, one scan at a time, no true call fails as "busy" because of a serve that gave up, no lock outlives its process, a command that was cut takes its link with it, a serve that holds the display can be reached, and every call ends, also at a Ctrl-C of serve during a command. The same rules hold for real processes: `TestManyProcessesShareTheDisplay`. |
| | `LinkScan.cfg` | Fails: the lock came after the scan, so two scans blocked each other. Go test: `TestFindRefusesBusyBeforeTheScan`. |
| | `LinkFree.cfg` | Fails: a serve that cannot connect kept the lock while it sent its queue away. Go test: `TestServeConnectFailureLetsWaitingCallsFallBack`. |
| | `LinkGhost.cfg` | Fails: serve ran the call of a client that had left. Go test: `TestServeSkipsAClientThatLeftTheQueue`. |
| | `LinkSocket.cfg` | Fails: two serves on a stale socket file; the second one removed the socket of the first. Go test: `TestServeNeedsTheLockToChangeTheSocket`. Windows has no device lock, so it keeps this risk. |
| `Buzz.tla`: a melody in several buzzer frames, with Ctrl-C, a link drop, a firmware slip and an upload after it (firmware 3.x commit b716842) | `Buzz.cfg` | Passes: the frames play in order, each once. The silence between two frames is at most one write delay, and a frame loses at most one write delay plus the slip at its end. An upload on the same link never holds a note. |
| | `BuzzClose.cfg` | Fails: Ctrl-C closes the link at once. While the ACK of a frame is open, `play` then ends with no stop frame, and the frame plays to its end, up to 30 s. |
| | `BuzzNewLink.cfg` | Fails: the end time of the melody is in the `Device`. After a link drop, or in another process, an upload does not wait, and a note holds through the refresh. |
| | `BuzzFix.cfg` | Passes: Ctrl-C sends the stop frame before it closes the link, after the ACK that is open, and the end time is noted at the send and outlives the link. The buzzer is then silent within two write delays. |
| | `BuzzStop.cfg` | Fails: `buzz` sent no stop frame on Ctrl-C. Go test: `TestServeCancel`. |
| | `BuzzHeld.cfg` | Fails: an upload right after `buzz` held a note through the whole refresh, because the ESP32 loop does not serve the buzzer during a refresh. |
| | `BuzzCap.cfg` | Fails: a frame planned at exactly 30 s loses the firmware slip at its end. |
| | `BuzzCut.cfg` | Fails: a second frame that comes faster than the first one stops its last note early. A gap of the same size is the other side of this; no client rule removes both. |
| `Keys.tla`: claim, rotate-key and unclaim, with a stop, a power loss or a lost reply at any step | `Keys.cfg` | Passes: the key file, or its staged copy, always opens the display, and a rotation keeps the old key in FILE.old. A power loss can undo none, some or all of the changes that no folder sync followed. |
| | `KeysSharedFix.cfg` | Passes: two displays and one `-key-file`. `claim` refuses a named file that exists, so one file never serves two keys. |
| | `KeysCheck.cfg` | Fails: `claim` looks for the named key file before it has the device lock. A key file that comes after that look loses its key. On Linux and macOS the device lock leaves a very short time for this; Windows has no device lock. |
| | `KeysSame.cfg` | Passes: two displays with one key in one `-key-file`, with claim and unclaim. |
| | `KeysSameRotate.cfg` | Fails (accepted, ADR 5): `rotate-key` on such displays. The second rotation removes a key that one display still needs. |
| | `KeysShared.cfg` | Fails: `claim` with the key file of another display replaced its key. Go test: `TestClaimKeepsAnExistingKeyFile`. |
| | `KeysLate.cfg`, `KeysEarly.cfg` | Fail on purpose: the key is saved after CONFIRM, or promoted before ROTATE_CONFIRM. |
| | `KeysNoDirSync.cfg` | Fails (open, Windows only): no folder sync, so a power loss just after a claim can lose the new key. |
| | `KeysReorder.cfg` | Fails (open): POSIX lets a file system keep a late rename and lose an earlier one. A stop just after a rename, then a new rotation and a power loss, can then lose the key. File systems with an ordered journal, such as ext4, do not do this. |
| | `KeysReorderFix.cfg` | Passes: a folder sync before each rename too. |

`./check.sh` runs all of them and compares each result with `expected.txt`: the broken rule, or "pass" with the exact count of distinct states. A count that changes with no change of the model means that a config lost a part of its runs. It needs Java, and `$TLC` names the `tla2tools.jar` file of the tlaplus releases. Last run: TLC 2026.12.06, about one minute.

`./trace.sh` records runs of the real CLI on a fake BlueZ, and TLC checks that each one is a run of `Link.tla`. A damaged copy of each run must be refused.

A model that fails shows a fault: an old one that is fixed, a wrong order on purpose, or an open limit. Each fault counts only when a Go test shows it too.

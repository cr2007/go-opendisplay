# 4. Link handling

- Status: accepted
- Date: 2026-12-04

## Context

A BLE link can drop at any time, a display can repeat a frame, and a session can expire. The caller must be able to tell these cases apart.

## Decision

1. **Timeouts.** The timeouts come from py-opendisplay. The firmware can block SPI for about 60 s, so the long timeouts stay long (`authTimeout` and the constants next to it).
2. **Stray challenges.** A display can send the step-1 challenge twice. The second one can arrive after the handshake and after the drain. The rule of item 2b skips it after another command, and `authenticate` skips repeated challenges. Test: `TestStrayChallengeIsSkipped`.
2b. **A reply counts only for its command (2026-12-28).** A reply that comes after the time limit of its command can arrive after `drain` and before the reply of the next command. `sleep` then took it as "no refusal" and said "Deep sleep sent." while the display refused, `raw` printed it, and each other command failed with an error about a reply that was not its own. Now `readReply` skips each reply that does not repeat the opcode of the command (`answers`), within the same time limit.
   - It covers each command that waits for one reply: all that use `roundTrip`, and `DeepSleep` and `PowerOff`. The SEC2 fragments had the rule already.
   - The data and the END of an upload need no such rule. The display answers in order, so an old reply comes before the reply to START.
   - Firmware 2.27.1 and 3.5.0 repeat the opcode in each reply, also in a refusal. Old firmware is one exception: it refuses a compressed START with FF FF. The last DATA frame of an uncompressed write is the other: its reply is 0x72. The upload code reads it, but `raw` with such a frame now gives a timeout.
   - A display that sends only wrong replies now gives `ErrTimeout`, not "unexpected reply".
   - Limits: a late reply with the same opcode still counts. The refresh result 0x73 has the opcode of the LED command.
   - Tests: `TestLateReplyDoesNotAnswerTheNextCommand`, `TestOnlyALateReplyIsATimeout`.
3. **Renew.** While a renew runs, the `renewing` flag stops the handshake's own round trips from starting a second renew. A failed renew keeps the old session: the client never falls back to plaintext. Test: `TestFailedRenewKeepsSession`. It also keeps the protocol (2.x or SEC2) of that session (2026-12-28): one forged `00 50 05` in a renew selected SEC2 before any proof, and each later command on a 2.x display then failed (`TestRenewAfterAForgedVersionAnswer`). Only a good renew ends the lost state: a late sealed reply of the old session cancelled the renew before (`TestLateReplyDoesNotEndTheWaitForARenew`).
4. **Drops.**
   - A command on a closed link fails at once with `ErrDisconnected` (`TestClosedLinkReturnsDisconnected`).
   - A drop during any write, also a pipe data write, gives `ErrDisconnected`, not the transport error, so a caller can tell a drop apart (`Device.write`, `TestDropDuringWriteReturnsDisconnected`, `TestUpdateLostLinkDoesNotGoFull`).
   - For Reboot and PowerOff, a drop during the write is success (`TestRebootOnDroppedLinkSucceeds`). A display can still answer a command just before it resets.
   - For a command with no reply, silence or a dropped link counts as success. It is not a proof that the command arrived (ADR 17 item 3).
5. **Renew before an upload.** The session life is absolute, and the display checks it on every inbound frame: firmware 2.27.1 in `isAuthenticated` for each command (`src/encryption.cpp:232-266`, `src/communication.cpp:379`), 3.x at the same point (`docs/SECURITY_V2.md` 9.6). A session that ends in the middle of an upload turns every frame in flight into `[00][cmd][FE]`, and a 2.x display drops the link after 10 of them (`src/communication.cpp:83-93`). The client then fails with `ErrSessionLost` after part of the upload. The renew at 90% of the life leaves only 6 s of a session of 60 s, the shortest that 3.x allows. A START of an upload (0x70, 0x76, 0x80) therefore also renews when less than `uploadSessionMargin` (2 minutes) is left, but never before half of the life has passed (`renewFor`, `TestUploadRenewsAShortSessionEarly`). For a life of 20 minutes or more the 10% rule already leaves 2 minutes or more, so nothing changes. The 2 minutes are not enough for a slow link with a short session (#3), so an upload also estimates its send time (2026-12-23): the uncompressed bytes times the time per byte of the last transfer, plus `uploadSendMargin` (1 minute, the mandatory refresh window of the AWS SDKs). When the session has less than that left, it renews before START (`startUpload`), whatever its age. A session that used less than 10% of its life is never renewed for the estimate: a new one is not much longer. The renew never runs between START and the END reply. Only a transfer of 4096 bytes or more sets the rate (`noteRate`), and the refresh wait is not in it. Before the first such transfer the client takes 1 ms per byte (1000 bytes/s). That is a low figure: the slowest measured send, a noise frame at ATT MTU 256, took 4.2 s for 48000 bytes (#3), and the same frame in 20-byte writes comes to about 51 s (940 bytes/s, estimated, not run). With the default life of 3600 s a panel of 800x480 adds no HELLO. No preset sets a life below 300 s: they keep 0, which 3.x takes as 3600 s. A user can set any value, and 3.x raises 1 to 59 to 60 (`shared/core/od_sec2.c` `timeout_s`), so the rule holds from 60 s. The estimate is not a promise: a link that gets slower, or an upload longer than the whole life, still fails, and the caller tries again. No 3.x display ran this. Tests: `TestUploadRenewsWhenTheSendOutlastsTheSession`, `TestUploadUsesTheRateOfTheLastSend`, `TestUploadWithTheDefaultLifeSendsNoExtraHello`.
6. **Reconnect stays with the caller (2026-12-14).** stillboard sends a frame again once on a new link after `ErrDisconnected` or `ErrSessionLost`. The library adds no helper for it. A reconnect must read the config again, keep the device lock and the reboot flag, and repeat only a command that is safe to repeat (the table in ADR 17 item 2), and each client holds that state in its own way. The CLI shell scans and connects again after a drop (`reopen`); a one-shot command ends with the error and its hint.

## Consequences

- `errors.Is(err, ErrDisconnected)` is the one test for a lost link.

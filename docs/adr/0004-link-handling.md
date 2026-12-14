# 4. Link handling

- Status: accepted
- Date: 2026-12-04

## Context

A BLE link can drop at any time, a display can repeat a frame, and a session can expire. The caller must be able to tell these cases apart.

## Decision

1. **Timeouts.** The timeouts come from py-opendisplay. The firmware can block SPI for about 60 s, so the long timeouts stay long (`authTimeout` and the constants next to it).
2. **Stray challenges.** A display can send the step-1 challenge twice. The second one can arrive after the handshake and after the drain. `roundTrip` does not take it as the reply to the next command, and `authenticate` skips repeated challenges. Test: `TestStrayChallengeIsSkipped`.
3. **Renew.** While a renew runs, the `renewing` flag stops the handshake's own round trips from starting a second renew. A failed renew keeps the old session: the client never falls back to plaintext. Test: `TestFailedRenewKeepsSession`.
4. **Drops.**
   - A command on a closed link fails at once with `ErrDisconnected` (`TestClosedLinkReturnsDisconnected`).
   - A drop during any write, also a pipe data write, gives `ErrDisconnected`, not the transport error, so a caller can tell a drop apart (`Device.write`, `TestDropDuringWriteReturnsDisconnected`, `TestUpdateLostLinkDoesNotGoFull`).
   - For Reboot and PowerOff, a drop during the write is success (`TestRebootOnDroppedLinkSucceeds`). A display can still answer a command just before it resets.
   - For a command with no reply, silence or a dropped link means that the command arrived.
5. **Renew before an upload.** The session life is absolute, and the display checks it on every inbound frame: firmware 2.27.1 in `isAuthenticated` for each command (`src/encryption.cpp:232-266`, `src/communication.cpp:379`), 3.x at the same point (`docs/SECURITY_V2.md` 9.6). A session that ends in the middle of an upload turns every frame in flight into `[00][cmd][FE]`, and a 2.x display drops the link after 10 of them (`src/communication.cpp:83-93`). The client then fails with `ErrSessionLost` after part of the upload. The renew at 90% of the life leaves only 6 s of a session of 60 s, the shortest that 3.x allows. A START of an upload (0x70, 0x76, 0x80) therefore also renews when less than `uploadSessionMargin` (2 minutes) is left, but never before half of the life has passed (`renewFor`, `TestUploadRenewsAShortSessionEarly`). For a life of 20 minutes or more the 10% rule already leaves 2 minutes or more, so nothing changes. The margin is a bound and not a promise: an upload that needs more time than is left still fails, and the caller tries again. The real duration of an upload on a link is not measured.
6. **Reconnect stays with the caller (2026-12-14).** stillboard sends a frame again once on a new link after `ErrDisconnected` or `ErrSessionLost`. The library adds no helper for it. A reconnect must read the config again, keep the device lock and the reboot flag, and repeat only a command that is safe to repeat (an upload is; a config write or a claim is not), and each client holds that state in its own way. The CLI shell scans and connects again after a drop (`reopen`); a one-shot command ends with the error and its hint.

## Consequences

- `errors.Is(err, ErrDisconnected)` is the one test for a lost link.

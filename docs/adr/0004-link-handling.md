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

## Consequences

- `errors.Is(err, ErrDisconnected)` is the one test for a lost link.

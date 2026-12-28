# 2. Firmware 2.x session

- Status: accepted
- Date: 2026-12-04

## Context

Firmware 2.x encrypts with AES-128-CCM. The key of a session comes from the 0x0050 challenge-response. The facts below are from firmware 2.27.1 `src/encryption.cpp` and py-opendisplay `crypto.py`.

## Decision

1. **Frame format.** A sealed command is `[cmd:2][nonce:16][ct][tag:12]`. The plaintext is `[len:1][payload]`, and the AAD is the opcode. The nonce of a reply is `session_id:8 || counter:8`, big-endian (`encryption.cpp:195-205`). CCM uses only nonce bytes 3 to 15, so `session.open` compares the full session id itself. The length byte limits a sealed payload to 255 bytes: a longer payload is an error, not a wrap (`TestSealedPayloadLimit`).
2. **Replies only go forward.** The firmware reply counter starts at 0 in each session and only increases (`encryption.cpp:207-211`, `resetNonceState`, `encryptResponse` at 810-814). `session.open` refuses a counter at or below the last accepted one. It moves the counter only after the tag check, so a forged frame cannot move it. Tests: `TestReplayedReplyRejected`, `FuzzSessionOpen` (property P3).
3. **Direction bit (firmware finding H4).** One key serves both directions, and the reply counter starts at 0. A command counter that starts at 0 would use the same CCM (key, nonce) as a reply. The client starts its command counter at 2^63. The firmware accepts any counter above the last one (`nonce_window.h`), and its own replies never reach 2^63. Model: `spec/tla/Session.tla`; `SessionToday.cfg` gives the counterexample. Test: `TestCommandAndReplyNoncesDiffer`. A client session also refuses a reply with a counter of 2^63 or more. That counter is from a client command, which a peer without the key can send back. Test: `FuzzSessionReflectedCommand`.
4. **One counter, one lock.** A mutex guards the command counter: a repeated CCM nonce breaks the cipher. Proof: `spec/lean/Nonce.lean` shows that no nonce repeats in a session, also between commands and replies, for up to 2^63 frames in each direction. The code does not check this limit.
5. **Plaintext replies.** In a session, 2.x seals each reply, also a short ACK, with the exceptions of item 12. (Corrected 2026-12-28: this item said that direct-write ACKs are plaintext. The source of tag 1.3, the first with encryption, seals them already.) The replies to FIRMWARE_VERSION and AUTHENTICATE are always plaintext. The client decides by opcode, not by length: the 46-byte version reply looked sealed by its length (`TestFirmwareVersionIsPlaintextInSession`).
6. **A plaintext pipe ACK is forged.** In a session the firmware seals every pipe data ACK, so `acceptPlain` drops a plaintext `00 81`. Else a peer without the key could mark chunks as received. The pipe recovers from a lost ACK. Model: `spec/tla/Pipe.tla` (`PipeForge.cfg`). Test: `TestPlaintextPipeACKDropped`.
7. **What is sealed.** `wrap` seals every command except AUTHENTICATE, also during a renew inside a session.
8. **Handshake.** `authenticate` runs the two steps on a plaintext link and checks the device proof, so a peer without the key cannot fake success. At a new handshake the device drops the old session and sends a fresh challenge. `deriveSessionKey` follows the firmware function of that name. Golden vectors come from py-opendisplay through `tools/oracle/gen_crypto.py` (`TestSessionCryptoGolden`).
9. **Handshake answers.** `00 50 03` means that encryption is off. A 2.x display with encryption off refuses a key (`TestNotConfigTwoX`). A command that fails the tag check gets `[00][op][FF]`, and the firmware does not run it.
10. **Panic on a bad key length.** `cmac` panics, because the callers check the key length first.
11. **AUTH_STATUS_ERROR.** `[00][50][FF]` is the generic AUTHENTICATE error, not a failed tag check. Firmware 2.27.1 sends it for a server nonce older than 30 s, a failed CMAC or key derivation, and a request of a wrong length (`src/encryption.cpp:640`, `:653`, `:669`, `:684`, `:709`, `:721`). `plainErr` leaves it to the handshake, which reports an `AuthError` with status `0xFF`. Before, it became `ErrIntegrity`, and `opendisplay` told the user that the key file was wrong (`TestAuthStatusErrorIsNotIntegrity`).
12. **Only a short list of plaintext replies counts (2026-12-28).** The firmware seals each reply in a session, except authentication, version and a reply whose third byte is `0xFE` or `0xFF` (`communication.cpp:361-412`, commit 2cd03db; the same rule in tag 1.3, the first with encryption). It also sends the ACK of a config save in plaintext, because the save ends the session first (ADR 10 item 3). `acceptPlain` takes only these replies. A failed seal gives a plaintext `FF cmd 00`, and the client drops it: the command then fails with a timeout. One more case needs the clock: 2.x checks the session life at each reply (`encryption.cpp:239-251`), so a session that ends in the refresh gives the result `00 73` or `00 74` in plaintext. `lateRefresh` takes it only when the session life is over, less 2 s. Without this, `Send` failed after 90 s for a frame that the panel shows (`TestSessionThatEndsInTheRefresh`). When the client does not know the life ([SetSessionTimeout](../../device.go), or a config read), it drops the result, because a peer without the key can send the same bytes.
    - Before, `acceptPlain` was a list of refused frames, with one more frame for each fault found: the pipe ACK, then the config chunk. A peer without the key could still answer an upload with `00 70`, `00 71`, `00 72` and `00 73`. `Update` then reported a full refresh and kept the frame in its state, so the next `Update` of the same image sent nothing. A forged `FF 40 00` also read as "no config", so `write-config` named no lost packets.
    - The ACK of a config save stays without proof. A read after the next handshake is the proof.
    - Tests: `TestPlainRepliesOfASession`, `TestForgedPlainRepliesDoNotFakeAnUpload`, `FuzzPlaintextConfigIgnored`.

## Consequences

- The client never reuses a CCM nonce, also against firmware that has finding H4.
- A replayed, old, forged or foreign reply never reaches a caller.

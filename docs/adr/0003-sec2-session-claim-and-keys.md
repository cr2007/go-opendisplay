# 3. SEC2 session, claim and keys

- Status: accepted
- Date: 2026-12-04

## Context

Firmware 3.x (Firmware_Unified) replaces the 2.x session with SEC2. The source is Firmware_Unified `docs/SECURITY_V2.md` revision 5 and the py-opendisplay `sec2` package. The test vectors in `testdata/sec2_vectors.json` are py-opendisplay v8.6.0 `tests/fixtures/sec2_vectors.json` (MIT). Firmware_Unified tests against the same file. This client never ran SEC2 on 3.x hardware: the vectors are the proof.

## Decision

### Session

1. **Which session.** `Device.authenticate` opens the session that the display asks for. A claimed 3.x display refuses the 2.x handshake with `00 50 05`; the client then opens SEC2 with the same key (`TestSec2PipeUpload`). An unclaimed 3.x display answers `00 50 03`, as a 2.x display with encryption off does. The firmware version tells them apart. An unclaimed 3.x display is open with no session, and `Unclaimed` reports it (`TestSec2UnclaimedWithKey`). A migrated display keeps its 2.x key as the device key K_dev.
2. **Typed nil.** `authenticate` returns a literal `nil`, because a nil `*sec2Session` in a `sealer` interface is not nil.
3. **Open a session.** `sec2Authenticate` reads SEC_STATUS for the uid, then runs HELLO and FINISH (section 9.2). SEC_STATUS is `[00][54][ver][state][flags][window:2][uid:8][timeout:2][dflags][renders]` (section 5.1). The client reads the uid at each open and does not store it with the key; section 4.3 allows both. A device that reports another uid still needs K_dev to pass FINISH. To store the uid would change the key file, and that needs a test on 3.x hardware first.
4. **Keys.** The KDF input is `0x01 || Label || 0x00 || Context || 0x00 0x80` (section 2.1). `sec2NewSession` derives the session from the PRK and the transcript (section 9.3). The timeout is 2 bytes LE, in seconds. The public key goes out as `X || Y`, without the SEC1 `0x04`. `ecdh.P256().NewPublicKey` checks that the device point is on the curve.
5. **Record layer.** Each direction has its own AES-CCM key and a strictly increasing 32-bit counter. The nonce is `direction || counter:4 LE || 8 zero bytes` (section 9.4). `wrap` turns `[cmd:2][payload]` into `[cmd:2][ctr:4 LE][ct][tag:12]`. Each call takes a new counter, so a resend is never a replay. A mutex guards it: a repeated counter repeats a CCM nonce. A device reply is `[E5][ctr:4 LE][ct][tag]`. The session id binds SEC_KEY and never goes on the wire.
6. **Plaintext set.** The opcodes of `sec2PlainSet` are never sealed (section 6, rule 1), and they do not move the counter (`TestSec2PlaintextSet`). `acceptPlain` takes only the session-gone frame `[00][cmd][FE]`, a SEC error, or a plaintext-set reply.
7. **Bad frames.** A stale counter or one bad tag discards the frame (`errDiscard`), and the read goes on. Three bad tags in a row end the session; a good record resets the count (`TestSec2ThreeBadTagsEndSession`, `TestSec2GoodRecordResetsBadTags`).
8. **Fragments.** `sec2Fragments` splits a handshake message into `[00][cmd_lo][sub][frag]` fragments of frag_max bytes. An empty body is one empty LAST fragment (section 3.3). `sec2Exchange` sends each fragment with a write response and joins a reply of fixed size. It skips frames of other commands and keeps to the split that the client asked for. Property P4 (`FuzzSec2Exchange`) checks it on untrusted replies.

### Claim

9. **Flow** (section 8, py-opendisplay `sec2/claim.py`). The display makes K_dev and sends it wrapped. `begin` sends Qc and gets dflags, Qd and the commitment Cd. `nonce` reveals Nc, gets Nd and the wrapped key W, checks the commitment, unwraps K_dev and computes the code. Both sides show the same 6-digit code. The display shows it with a space.
10. **The user confirms.** `confirm` sends CONFIRM only when the typed code matches, and checks the device proof. A code that differs is never sent, and the claim is aborted (`TestSec2ClaimWrongCode`).
11. **Save before the commit.** The client saves the key before CONFIRM. After the display commits, a lost reply or a failed save would leave a key that nobody holds. A failed save aborts the claim, and the display never gets CONFIRM (`TestSec2ClaimSaveFailsAborts`, `TestSec2ClaimVectors`).
12. **Abort.** After a failed step the client sends ABORT and returns the first error. A lost ABORT reply changes nothing.
13. **2.x refuses at once.** 2.x never answers SEC_STATUS. `BeginClaim` reads the plaintext firmware version first and stops at once, not after a timeout (`TestBeginClaimRefuses2x`).

### Rotation and unclaim

14. **Flow** (section 11, py-opendisplay `sec2/keys.py`). CMD_SEC_KEY is sealed only. The display stores the change first and then replies. It drops the session after ROTATE_CONFIRM and after UNCLAIM. UNCLAIM carries `A5 5A`, which guards against a stray command.
15. **Stage before the commit.** The new key is staged after ROTATE and before ROTATE_CONFIRM, as in py-opendisplay (`TestSec2RotateVectors`). A failed save sends no ROTATE_CONFIRM: the display keeps the old key and the session stays (`TestSec2RotateSaveFails`). The ROTATE_CONFIRM tag binds the `sid` of the session, so `RotateKey` renews a session near its end before ROTATE and never between ROTATE and ROTATE_CONFIRM (`TestSec2RotateNoRenewBeforeConfirm`).
16. **Staged key file.** `stageKey` writes the new key as `FILE.new`. Only `promoteKey` changes the key file, after the new key opened a session; the old key stays as `FILE.old`. `PromoteKey` writes `FILE.old` and then the key file with `SaveKey` (temporary file, then rename), so the key file always holds a whole key. The first version moved the key file away first: a crash between the two moves left no key file, and `open` then stopped before it tried `FILE.new`. It also promoted a staged file that held no key. A new `FILE.old` replaces the last one: after a promote, the display no longer accepts that key. When the display refuses the key and a staged key exists (a rotation whose ROTATE_CONFIRM reply was lost), `tryStaged` opens with the staged key and promotes it. On Windows a rename over a file fails while another handle holds it open (a virus scanner, a second process): `replaceFile` tries again for up to 2 s on access denied or a sharing violation, as `cmd/internal/robustio` in Go does.
17. **No plaintext with a key.** A peer that says it is not claimed (SEC2 status, or AuthNotConfig on firmware 3) cannot prove the key, and a cloned address is enough to say it. With a key, `Open` returns the device and `ErrUnclaimed`, and only `claim` and `unclaim` go on with it (`TestOpenKeyFileRefusesUnclaimedPeer`). Cost: after a factory reset, the user claims again or deletes the key file (security audit 2026-12-10).
18. **Name targets.** A name target takes the first advert with that name. When the display found has no key file but the key folder holds keys of other displays, `CheckNamed` refuses it, because a spoof can use the same name (`TestCheckNamedRefusesUnkeyedDisplay`). An open display next to a claimed one is targeted by address.
19. **Button claim.** In a kind HOLD session (dflags bit 4 in the BEGIN reply), CONFIRM with the right tag gets `[FF][55][03][10]` ACCEPT_PENDING until the user holds the button a second time (firmware 3.5.0 `shared/core/od_sec2.c:896`; `docs/SECURITY_V2.md` 8.9 and 13.3a). It is not a failure and the display does not count it. `sendConfirm` sends the same CONFIRM again every `acceptPoll` (1.5 s; the spec says 1 to 2 s) and calls `OnAcceptPending` once. It stops at the first answer that is not ACCEPT_PENDING. The key is already saved before the first CONFIRM (item 11), so a drop after the hold leaves a claimed display that the saved key opens. The display closes the window after 60 s (`OD_CM_ACCEPT_MS`) and then answers BAD_STATE. At `acceptWindow` (65 s) the client sends ABORT and stops. Both give `ErrAcceptTimeout`, and the CLI hint says to claim again. A link drop after the prompt does not: the hold may have claimed the display, and the saved key then opens it (`TestSec2ClaimAcceptDropIsNotTimeout`). Before, ACCEPT_PENDING was a failed claim, and the display then timed the window out, which costs one of the three codes. Tests: `TestSec2ClaimAcceptPending`, `TestSec2ClaimAcceptWindowCloses`, `TestSec2ClaimAcceptGivesUp`. A real accept hold is not tested: no display with a button and 3.x firmware was available.
20. **Error texts.** `Sec2Error` has a text for BAD_STATE (0x02), BUSY (0x0C), LOCKED (0x0E), WRONG_TRANSPORT (0x0F) and ACCEPT_PENDING (0x10), as `docs/SECURITY_V2.md` 3.2 defines them (`TestSec2ErrorTexts`).

## Consequences

- No lost reply can leave a display with a key that no file holds.
- The code follows the spec section by section; a spec revision means a check of each section named here.

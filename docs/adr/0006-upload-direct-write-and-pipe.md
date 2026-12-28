# 6. Upload: direct write and pipe

- Status: accepted
- Date: 2026-12-04

## Context

A frame goes to the display in one of two ways. Direct write (0x70 to 0x72) sends the frame in order. The pipe (0x80 to 0x82) is a sliding window with selective repeat and selective ACKs (SACK). The firmware rules below are from firmware 2.27.1 `src/display_service.cpp`. The fake firmware (`fakefw_test.go`) follows them.

## Decision

### Direct write

1. **No second START.** Any START error ends the upload: the client never sends a second START (`TestDirectWritePanelBusyDoesNotRetry`). `{FF FF}` or `{FF 70}` to a compressed START can mean that the display refuses compression (`errCompressionRefused`), so the client starts again with raw data. Firmware 2.27.1 sends `{FF 70}` for a wrong size or bad zlib data (`display_service.cpp:2276-2295`), and 3.4.0 also when compression is off.
2. **Auto-complete.** When its buffer is full, the device ends the transfer and refreshes by itself. It then did not get the etag of the frame, so `send` reports `auto`.

### Pipe

3. **Negotiation.** `negotiatePipe` sends 0x80, also for a partial update. Firmware without the pipe does not answer. A nil result with no error means: use direct write, or for a partial, send a full frame.
   - **A wrong size stops the upload (2026-12-28).** NACK 03 to a full START says that the total is not the frame size of the display (2.27.1 `display_service.cpp:2905-2908`, 3.4.0 `od_xfer.c:722-749`). Before, the client then used direct write. On a panel with one plane, 2.27.1 does not count the bytes of an uncompressed direct write (`display_service.cpp:2503-2605`), so it showed the wrong frame and the client reported success. Direct write uses the same total, so it cannot help. Now the upload gives an error (`TestSendStopsAtAFrameSizeRefusal`).
4. **At least one frame.** The client sends one data frame also for empty data, so that the END checks run.
5. **Auto-complete.** An uncompressed full frame always auto-completes, and then the client must not send END.
6. **SACK.** A SACK names the highest index seen, and mask bit i stands for chunk highest-1-i. The firmware updates highest-seen also for a frame out of order. It buffers an out-of-order frame (when selective), sends a gap ACK when the gap opens, and then one per nEff later frames. Drained frames count toward that cadence. A duplicate of an old chunk gets an ACK at once only when no gap is open. In a gap it counts as one more frame out of order (2.27.1 `display_service.cpp:3076-3087`, 3.4.0 `od_pipe.c:597-610`).
7. **Tail probe.** A tail shorter than the ACK cadence never earns a cadence ACK. The client resends the first frame of the tail at once, because a duplicate draws an immediate ACK. The 500 ms timer (`pipeTailFlush`) repeats a lost probe (`TestPipeTailProbeNoIdleWait`).
   - **Loss in the tail (2026-12-28).** With an open gap in the tail, the display gives only one ACK for the gap, and then none before nEff more frames. The client did not know of a second lost chunk, and it repeated only the base chunk, which can be on the display already. So two lost chunks with a good one between them, or one lost chunk and its lost gap ACK, stopped the upload ("no ACK progress after 3 probes") or held a raw partial for 90 s. Now a silence at the tail sends each chunk with no ACK again, and the short timer also runs with an open gap. The fakes gave an ACK for each duplicate and hid this. `TestPipeTailRecoversFromEachLoss` plays each loss of a tail of 1 to 7 chunks: 346 of 508 cases failed before. The first version of this fix ended an upload after 1.5 s of silence, so a link that stalled for 1.6 s lost the image. The waits at the tail now double (0.5, 1, 2, 4 and 8 s) and end after 15.5 s, about the 15 s of three normal timeouts (`TestPipeTailSurvivesAStall`).
8. **Rewind once.** The client rewinds to the first hole and resends from there. It records the base of the last rewind, so stale ACKs cannot start the same rewind again. A further ACK for that base counts against the bound of ACKs without progress. Else a display that repeats one gap ACK holds the upload for ever. Test: `FuzzPipeRepeatedACK`.
9. **Trust no ACK for frames not sent.** A stale or forged ACK can name frames that were not sent yet. The client ignores those bits, or it would never resend those frames when they get lost (`TestPipeIgnoresACKForUnsentFrames`). In a session a plaintext ACK is dropped (ADR 2).
10. **End.** A tail-flush ACK can come before the END ACK.
11. **State stays a slice and a map, rejected change.** The state of 1000 chunks (`acked []bool`, `pending map[int]int`) took 9 us in total for a fake ACK stream with a hole in every seventh window (11 allocs, 88 B). A full upload takes about 15 s. A bitset and a slice could save less than 6e-7 of that, so they are not worth the change (2026-12-09).
12. **Gate refusals.** A 3.x display in claim mode or in quarantine refuses each command that claim mode does not allow, among them every upload START (direct write, partial and pipe), with `[FF][cmd][FD]` or `[FF][cmd][FB]`. `[FF][51][FC]` refuses ENTER_DFU on an unclaimed display (`shared/core/od_gate.c:92-107`, `docs/SECURITY_V2.md` 3.4 and 7.12). A claimed display sends the refusal sealed. `read` gives `ErrClaimMode`, `ErrQuarantined` or `ErrClaimFirst` for both forms. A refused pipe START does not fall back to direct write, because the gate refuses that too. Before, the START fell through to direct write and the error was "direct write START refused: ff 70 fd" (`TestGateRefusalsHaveErrors`, `TestSealedGateRefusal`).
13. **Refresh failure.** After the END ACK, a 3.x display sends `[FF][82]` (pipe) or `[FF][72]` (direct write) when the refresh call itself fails (firmware 3.5.0 `shared/core/od_pipe.c:300-303`, `od_xfer_direct.c:288-292`). That is not the timeout `[00][74]`: the display took the frame and did not draw it. `awaitRefresh` gives `ErrRefreshFailed`, and `Update` drops its frame state as for any error. Before, the error was "waiting for refresh: unexpected reply" (`TestRefreshFailureNACK`).
14. **Progress with no data frame (2026-12-28).** The START of a compressed direct write holds the first bytes. A frame of one colour fits in it whole, so no data frame follows, and `Progress` never ran. The CLI then showed "sending" through the whole refresh. Now `Progress` runs one time with all bytes before END (`TestDirectWriteReportsDataThatFitsTheStart`).

## Consequences

- The upload time does not include the idle wait of the tail (measured: -10.4 % on a full frame).
- Model: `spec/tla/Pipe.tla` checks loss, reordering and forged ACKs.
- Proof: `spec/lean/Pipe.lean` proves for the real sizes (256 numbers, a window of at most 32, any count of chunks) that each chunk the client marks as done is on the display at its place. It assumes that frames and ACKs keep their order; they can get lost. `TestAckedIndexesMatchesLean` compares `AckedIndexes` with the Lean function on 400 rows. `spec/lean/check.sh` runs by hand.

# 7. Partial refresh and frame state

- Status: accepted
- Date: 2026-12-04

## Context

A partial refresh sends only the changed rectangle. It is fast and has no full flash, but it needs to know what the panel shows now. The display keeps an etag of the frame that it shows. The client keeps the frame in a `PartialState`, also in the `-state` file between runs. Model: `spec/tla/State.tla`.

## Decision

1. **When partial.** The firmware allows a partial refresh only on a MONO panel, with the x edges on the 8-pixel grid. Without pipe write or on a colour panel, every frame goes full (`TestUpdateNoPartialSupport`). A display that needs the whole panel in a partial gets the whole panel (`TestUpdatePartialFullFrame`).
2. **Two planes.** The partial stream holds the old plane, then the new one.
2b. **Each frame has an etag (2026-12-20).** A refresh that times out clears the etag on the display only when the frame has one. A `Send` with no etag then left the old etag, and the next partial could land on another frame (`StateTimeout.cfg`, `TestUpdateAfterTimedOutSendGoesFull`). So `Send` makes an etag when the options allow partial refreshes.
3. **Etag rules of the firmware.** A frame without an etag clears the shown one. Every NACK clears it. A display that shows another frame refuses the partial START; nothing changed on the panel, and the client sends a full frame (`TestUpdateEtagMismatchGoesFull`). After an auto-complete or an error the display holds no etag for the frame, so the state is cleared.
4. **A refused stream goes full.** When the display refuses the partial stream (a NACK, a stall, an END NACK), `Update` sends the full frame in the same call (`TestUpdateFailedPartialStreamGoesFull`). A lost link or a lost session returns the error, because a full frame would fail the same way (`TestUpdateLostLinkDoesNotGoFull`).
5. **Pipe only.** Partial refresh uses the pipe (0x80) only. A display without pipe write gets full frames. The 0x76 partial path is not built: no display without pipe write is at hand to test it. The library has no 0x76 frame builder.
6. **Full after N partials.** With `FullAfter`, a chain of partial refreshes ends in a full one: partials leave a ghost and fade the black. The count is in the state (`TestUpdateFullAfter`).
7. **Reboot.** A reset sets the reboot flag in the advert (firmware 2.27.1 `main.cpp:264`), and a connect clears it (`main.cpp:614`). So an advert with the flag comes from after the reset. After a reboot the panel shows the boot screen, and an unchanged frame must go again (`TestUpdateRebootedSendsUnchanged`). The CLI reads the flag at the connect (`link.rebooted`).
8. **State file.**
   - `PartialState.MarshalBinary` gives the same bytes as Python `to_bytes`. The `Partials` count goes in a trailer after the image, only when it is above 0. Python `from_bytes` checks only that the data is long enough, so it ignores the trailer. A file without it reads as 0 partials (`TestPartialStateCountTrailer`).
   - The CLI empties the file before it sends, so a process that stops during the send leaves no state, not a stale one (`StateCrash.cfg`, `TestStateEmptyDuringSend`).
   - The CLI reads the file after the connect, when it has the device lock. It read the file first until 2026-12-20: another upload with the same file could run in between, and an unchanged frame then sent nothing (`StateFixRace.cfg`, `TestUploadReadsTheStateAfterTheConnect`).
   - `saveState` writes a temp file and renames it: a stop never leaves a file cut short.
   - A missing or damaged file is no state. A damaged file gives a warning, and the next upload sends a full frame and writes a good file (`TestLoadStateDamaged`).
9. **A partial pipe always ends with END (2026-12-13).** The firmware ends an uncompressed pipe on its own only for a full frame: a partial transfer completes only on the explicit END (firmware 2.27.1 `display_service.cpp:3034-3040`, `:3113`). The client compresses a partial stream only when zlib makes it smaller, so a small change (one pixel gives a 2-byte stream) went uncompressed, and the client waited for an end that never came: 90 s, one probe, 90 s more, then a full frame. Both test fakes ended a raw partial on their own and hid this. Now each partial pipe sends END (`TestUpdateTinyPartialSendsEnd`), and the fakes follow the firmware.
10. **Full refresh for a large change (2026-12-14).** `UploadOptions.FullShare` makes `Update` send a full frame when more than that share of the pixels changed. A large partial change leaves more ghost than a full refresh. stillboard used 0.2 on its side; the library default 0 keeps the old behaviour. `partialAllowed` holds the three conditions of a partial refresh (pipe allowed, `FullAfter`, `FullShare`) in one place (`TestUpdateFullShare`). `changedShare` compares the sizes of the two frames, not their bounds, as `ComputePartialRegion` does: the saved frame has its origin at (0,0), so a sub-image of a larger canvas always got a full frame (2026-12-20, `TestUpdateFullShareOrigin`).

11. **An unchanged frame after a connect that sends no frame.** After a reboot, `info` or another program connects and clears the advert reboot flag. `Update` then sends nothing for an unchanged frame, and the panel keeps the boot screen (`StateFixIdle.cfg`, `StateFixOthers.cfg`). Seen on the display on 2026-12-20, after an image of another program, and after a reboot, `info` and 75 s. Sooner than about 60 s it goes right, because the air copy of the advert still has the flag. A trial that sends an unchanged frame as an 8 x 1 partial found both cases and then sent the full frame. An unchanged upload then took 12 to 17 s (4 runs) in place of 11 s (3 runs). So the check is an option, off by default (2026-12-21): `UploadOptions.Verify` and `upload -verify` (`TestUpdateVerify`). It does not count for `FullAfter`. The check keeps the rule of item 1: a display that needs the whole panel in a partial gets the whole panel, so on the tested display a call takes 17 to 20 s (3 runs). The firmware took the 8 x 1 trial there, but the config of the panel does not allow it.

## Consequences

- An upload by another program makes the state stale. The API doc of `Update` says what follows from that.

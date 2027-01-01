# 13. Preview terminal UI

- Status: accepted
- Date: 2026-12-04

## Context

`opendisplay preview` shows the dithered frame in the terminal before it goes to the panel. It uses Bubble Tea v2 and Lip Gloss v2, and kitty graphics when the terminal has them.

## Decision

### Look

1. **Ink on paper.** The styles use greys and weight only. The one hue is the colour ink of the panel, when it has one.
2. **What the cells show.** In the fit view, `cellPixels` scales the frame to the cell grid (one pixel per half cell) and dithers it again with its mode and palette. Each pixel is then a panel ink, and the tones of the dither stay. The most common ink per cell made a 50 % grey all one ink (`TestCellPixelsKeepTone`). In the 1:1 zoom the cells show the frame pixels.
3. **No colour.** A terminal with no colour gets shade glyphs. `luma` is the Rec. 709 luma in integers, so it is exact on every CPU.
4. **Rows never wrap.** Each line is cut to the window, because a wider line wraps and breaks the screen. `termtext.Clean` shows a control character as "?", as `ls` does: a newline, tab or carriage return in a file name or an error would break a row. The preview had its own rule, which let 15 direction and line characters pass, such as U+202E. Now it uses the rule for device text (`TestPreviewWorstCase`, 2026-12-28). The header keeps the display and the panel before the file name, which the user typed. `middle` cuts a file name in the middle, because file names differ most at the end. An error keeps its start, which says what is wrong.

### Kitty graphics

5. **When.** `kittyTerminal` reports a terminal that draws kitty Unicode placeholders. tuios sets `TERM_PROGRAM=ghostty` in a pane when its host draws them. The image id is the 256-colour foreground of the placeholder cells, so a terminal with fewer colours draws text instead (`useKitty`). Every cell carries the row and column marks, so a clipped cell keeps its part.
6. **Free by id.** A delete of all placements (`d=A`) does not reach the virtual placements of Unicode placeholders (kitty graphics spec). So `free` deletes each image by id when its frame goes out of use (`TestPreviewKittyFreesImages`).
7. **Free at quit.** The images are in the store of the alt screen. Bubble Tea v2 (v2.0.0 to v2.2.0) writes the output that waits at quit after it leaves the alt screen. So `freeAll` runs after the program ends, in a short visit to the alt screen that synchronized output hides.

### Timing and state

8. **Dither on rest.** A new dither starts once the controls are still for 90 ms. A late result of old settings does not replace the current frame (`TestPreviewDropsStaleFrames`). The busy mark shows only after 150 ms. With no motion, one redraw shows the busy text of a slow dither.
9. **Springs.** The bars follow a critically damped spring in closed form, so a slow frame cannot overshoot.
10. **One send at a time.** The state belongs to the sending goroutine until `sentMsg`.
11. **Volume.** A volume change waits for enter, because it writes the config of the display (`TestPreviewVolumeWaits`). The test beep is 2.7 kHz, the loudest note of the tested piezo.
12. **Startup.** The status line and the scan notes are off in the preview, because they would draw over the UI. Init asks for the cell size in pixels (`CSI 16 t`).
13. **Unasked input.** Input the program did not ask for must not crash it. x/ansi v0.11.9 panicked on a CSI sequence with 33 or more parameters, which a terminal or a paste can send (found by tuitest fuzz, `TestPreviewSurvivesLongCSI`).

### Settings

14. **Groups, help and reset (2026-12-20).** The settings were one list of nine names with no explanation and no way back. Now they are in four groups, each value has one line of help, and each name has an underlined letter that goes to it. A dot and a notch show what differs from the default; `x` and `X` reset. Six tasks take 34 keys in place of 51 (fill the panel 2 and 2, turn by 180 degrees 4 and 3, exposure 1.20 7 and 5, undo that 4 and 1, undo exposure 1.20, fit cover and tone 0.15 from tone 12 and 1, volume 30% 22 and 22; the meaning of a value had no key before). `TestPreviewTasks` holds the keys.
15. **No setting out of sight.** The list was cut at the window height, so at 64 x 14 the volume changed blind. A low window now drops the blank lines first, then the group names (`TestPreviewSettingsStayInSight`).
16. **Symbols.** The group symbols are plain Unicode glyphs of one cell, and each one has its name behind it. Icon fonts are not used: a terminal without them shows empty boxes.

### Send

17. **True send state (2026-12-24).** The status line showed "sending 100%" through the whole panel refresh, and "sending 0%" through a reconnect scan of up to 20 s. A link loss after the data went out showed "send failed", but the display can take END and refresh before its reply comes. A q during a send quit with no word and exit 0. Now the status line shows one stage word in a column of fixed width, so the bar does not move. `reconnecting` shows when the link must open again (`stale`). `sending` shows the percent. `refreshing` shows the spinner when all data is out (`progress`), as the "Refreshing panel" stage of upload does. The terminal progress bar is indeterminate in the two stages with no percent. After all data went out, `ErrDisconnected`, `ErrTimeout` or `ErrSessionLost` gives "Result not known: the display may show the new image." (`failText`). A refusal by the display stays "send failed". q and Ctrl-C still quit at once during a send. The line after the quit says that the send was stopped and the display keeps its old image, because the firmware refreshes only at the end of the data or at END (ADR 6 items 2 and 5). When all data went out, the line says that the result is not known (`stopNote`, item 23). Until 2026-12-28 the line came before the link closed and used the last progress on the screen. The send goes on until the close, which takes about 2 s, so the display could take the rest of the image after "keeps its old image". Now the preview closes the link, waits for the end of the send (item 22), and then writes the line. A send that ended well in that time gives "The display shows the new image." A second q to confirm the stop was not chosen. q and Ctrl-C quit at once everywhere in the preview, and a confirm adds a mode that shows only at a busy moment. A stopped send also changes nothing on the display, which recovers from the dropped link (ADR 12 item 2). The exit code stays 0, because the person asked to quit. Tests: `TestPreviewSendShowsTheRefreshStage`, `TestPreviewSendShowsTheReconnect`, `TestPreviewSendErrorAfterTheData`, `TestPreviewLinkDropAtEndLeavesTheResultOpen`, `TestPreviewQuitDuringASendSaysTheResult`, `TestPreviewSpinsDuringTheRefresh`.
    - **One message for each percent (2027-01-01).** The sender posted a message for each data block, and waited until the screen loop took it: 418 messages for 96,000 bytes. The loop makes a new screen for each message, so a slow CPU made the send slow. On riscv64 in CI, a test stopped at 62% after 12.6 s. Now the sender posts only a new percent, at most 101 messages. The CPU time of three send tests went from 7.7 s to 3.5 s. Test: `TestPreviewSendPostsEachPercentOnce`.
18. **A dropped link shows (2026-12-25).** The header said "not connected" only after a failed connect. A link that dropped with no send still looked connected until the next send. The link gives no event for a drop, and no new exported API was wanted. So a tick each second (`poll`) makes Bubble Tea draw the screen again, and `linkDropped` reads `stale`: a closed link, or a link that a restart closes. The header then shows "link dropped: the next send connects again". This is true, because a send opens the link again first (`reopen`). The check makes no BLE call, and the renderer writes no bytes when the screen did not change. The check skips while a send or an action runs, because that goroutine can replace the link. After the quit, no new tick starts, and the last one ends within 1 s. Tests: `TestPreviewHeaderShowsADroppedLink`, `TestPreviewPollsTheLinkEachSecond`.

### Errors

19. **Errors give the next step (2026-12-25).** The preview showed the raw error text and never the hint of `hint`. Only a failed connect got its hint, and only after the quit. Now a failed send, beep or volume write shows "hint:" and the action after the problem (`warn`, `failText`). After a failed connect, the header says only "not connected". The status line shows the error and its hint until the quit, also after other keys. A send then connects again (item 20). When one line is too narrow, `alert` puts the problem on its own line and cuts it at the end. The action wraps below it and stays whole. A long action can cover the lowest rows of the image and of the settings while it shows. A lost link after all data went out keeps "Result not known" with no hint (item 17). Below 64 columns the preview asks for a larger window, and the hint shows after the quit. Tests: `TestPreviewSendFailureShowsTheHint`, `TestPreviewFailedConnectShowsTheHint`, `TestPreviewLinkHintBeforeQuit`.
20. **Connect again with the same key (2026-12-27).** After a failed connect, the person had to quit and start again, and lost each setting. Now `s` connects again, and the footer says "s connect" until the display answers. The key and its place stay the same, so the hand does not move. The header shows "connecting", and the old error goes away. A note such as "not connected yet" goes away when the display answers or the connect fails, so it never hides the result.
    - The program never tries again by itself. The person knows when the display is awake or near, and the program does not.
    - One connect runs at a time. The quit waits for the last one and closes its link (item 22).
    - Tests: `TestPreviewConnectsAgainAfterAFailedConnect`, `TestPreviewConnectsAgainInTheTerminal`, and `TestPreviewConnectsAgainOnBlueZ` with the real program and Bluetooth off at the start.
21. **No key that does nothing (2026-12-27).** The footer showed "b beep" also with no link and on a display with no buzzer. Now it shows the key only when the display has a buzzer (`TestPreviewFooterShowsBeepOnlyWithABuzzer`).

### Quit

22. **One rule for the quit (2026-12-28).** The quit waited for a connect, and later also for a send (item 17), each with code of its own. A beep or a volume write also connects again after a link drop. A `q` in that time ended the program before the new link was closed, and the display stayed connected. Commit db2e056 had fixed the same cause for the first connect only.
    - Each use of the link is now a job, and each job goes through `onLink`. One job runs at a time.
    - The quit ends the context, waits for the last job, 10 s at most (`jobWait`), and then closes the link (`closeLink`). A job that did not start before the quit never starts.
    - The end of the context closes the link that a job uses, so a job that waits for the display ends at once. A write that BlueZ holds ends 0.1 s after that (ADR 8 item 34). A held Disconnect ends after 5 s.
    - The limit is for a fault that no other limit ends. Then the line after a stopped send says that the result is not known.
    - `closeLink` gives the message of the last job, and `stopNote` makes the line from it. So the quit waits one time only.
    - Tests: `TestPreviewQuitWaitsForEachUseOfTheLink`, `TestPreviewQuitStartsNoJob`, `TestPreviewQuitWaitHasALimit`, and `TestPreviewQuitDuringAReconnectClosesTheLink` with the real program.
23. **The write that the quit cuts can arrive (2026-12-28).** The line of item 17 counted only the data frames that BlueZ answered. The quit can cut the last write before its answer, and the display can still take it. The line then said "The display keeps its old image", and the display showed the new one.
    - The old image is certain only when the display cannot have all the data. The sender counts the bytes that went out, and one frame less than all of them gives "Result not known" (`whole` in `sentMsg`).
    - The status line after a link loss in the last data frame uses the same rule (`failText`). Before, it used the last progress message on the screen.
    - Tests: `TestPreviewStopNote`, `TestPreviewStopNoteAtEachFrame`, and `TestPreviewQuitNoteMatchesTheDisplay`, which compares the line with the display of the fake BlueZ.
24. **A stopped volume write says so (2026-12-28).** A `q` between the config write and the restart printed nothing, but the display already held the new volume. It did not use it, because it did not restart. Now a quit during the write says that the volume is not known, and gives the command that sets it again. That command writes the volume, so it is right in each case. Since 2026-12-31 there is no restart (ADR 11 item 5).
    - The reply of the save can get lost with the link, so after the quit even a success is not certain (`withLink` checks the context).
    - A write that ended before the quit prints its normal line. A stopped beep prints nothing, because it changes nothing.
    - Tests: `TestPreviewStopNoteOfAVolumeWrite`, and `TestPreviewQuitDuringAVolumeWriteSaysSo` with the real program.

### Reconnect

25. **The values come from the link in use (2026-12-28).** The preview read the panel, the upload options and the volume one time, at the first connect. After a link drop, another client can write a new config. The preview then sent a frame for the old panel and showed the old volume. Each job now gives the values of its link with its result (`linkValues`, `adopt`).
    - Another panel: `s` sends nothing. The preview shows the image for the new panel and asks for `s` again, because the person did not see that image yet. The partial state is dropped.
    - The same panel: the send goes on with the upload options of the new config, and the volume on the screen follows. A volume that waits for enter stays.
    - A display that has no buzzer any more: the volume goes away.
    - Not covered: a config that another client writes while the link of the preview stays open.
    - Tests: `TestPreviewTakesThePanelOfAReconnect`, `TestPreviewTakesTheVolumeOfAReconnect`, and `TestPreviewReadsTheConfigAgainAfterAReconnect` with the real program.

## Consequences

- A Bubble Tea upgrade needs a check of item 7 (`TestPreviewKittyFreesImages`).

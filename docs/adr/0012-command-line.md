# 12. Command line: commands, serve and shell

- Status: accepted
- Date: 2026-12-04

## Context

`cmd/opendisplay` is a CLI for people and for scripts. Each BLE connect costs seconds, so `serve` and `shell` keep one link open for many commands.

## Decision

### Output and exit codes

1. **Streams.** Results go to stdout, and status goes to stderr. The status line shows only on a terminal (`isTerminal` asks the terminal driver through `charmbracelet/x/term`, so a serial port or `/dev/zero` is no terminal).
2. **Exit codes.** A mistake on the command line (`usageError`) exits with 2. Ctrl-C during a send exits with 130 and prints "interrupted"; the next upload must succeed, so the firmware recovers from the dropped link (`TestHardwareUploadInterrupt`).
3. **Usage errors first.** A command calls `opener` only after it checks its flags, so a usage error comes before the scan. `claim` with no terminal cannot ask for the code, so it stops before the scan (`TestClaimNeedsTerminal`).
4. **Device choice.** `devFlags.find` takes the display that `-d` or `$OPENDISPLAY_DEVICE` names (`ble.FindTarget`). With no name it takes the only display in range (`ble.FindOnly`), and several displays are a usage error.
5. **Ctrl-C.** Ctrl-C closes the link, so a command that waits on the display returns at once.

### serve

6. **Socket.** `serve` listens on a Unix socket in `XDG_RUNTIME_DIR`, else in the temp folder. The listen runs under umask 0177, so the socket has mode 0600 from the start (`listenPrivate`, `TestServeSocketIsPrivateFromTheStart`). A socket file that no serve answers on is left from a crash, so a new serve replaces it; a running serve keeps its socket. Two serves that started together on such a file could both remove it, and the second one then removed the new socket of the first (479 of 3000 double starts, found by `spec/tla/Link.tla`, 2026-12-20). The first serve held the display, but no call reached it. So serve now takes the device lock before it touches the socket (`TestServeNeedsTheLockToChangeTheSocket`). Windows has no device lock and keeps the risk. For each request, serve changes the folder of the process to the folder of the caller. That is correct because serve runs one request at a time.
7. **Frames.** A frame from serve to the client is the type, a big-endian uint32 length and the data. The types are stdout, stderr, the exit code (the last frame), and "serve holds another display".
8. **One client at a time.** A client that stops half way through its request must not block the others, so `handle` gives up at the request deadline. A client can also leave while its request waits in the queue (Ctrl-C). `handle` started its command all the same, then took the closed socket as Ctrl-C and closed the display link, so the next client paid for a reconnect: with killed clients in the queue, 2 of 30 other calls failed on the display (2026-12-20). `clientGone` now reads the socket for 10 ms before the command starts and skips such a request (`TestServeSkipsAClientThatLeftTheQueue`). When serve stops during a call, the client gets "serve stopped before the command ended" and exit 1. It got exit 130 with no text before, as if the user had pressed Ctrl-C there (`TestServeStopsRunningCommand`).
9. **One session per link.** A second session on the link breaks the session of serve. So the key commands (claim, rotate-key, unclaim) and the config write open a link of their own; they also change the key file. When BlueZ had the link before this command connected (`sharedLink`), another program such as serve may use it and read the replies of this one. An error then gets a hint.

### shell

10. **Piped and terminal.** With no terminal, the first error stops the shell, as a script expects (`TestShellPipedStopsAtError`). A line too long for the scanner is an error, not the end of the input. On a terminal, Ctrl-C at the prompt drops the typed text, and a Ctrl-C typed before a line belongs to the prompt, not to the command. Ctrl-C during an upload stops it and returns to the prompt; Ctrl-D exits 0.
11. **Reconnect.** `reopen` connects again when the link is closed. After a reboot by `raw` the shell did not know of the drop, so the next command reconnects with one line; a planned reboot reconnects with no line. The shell uses the base context, because Ctrl-C ends the main context.
12. **Quotes.** `splitLine` splits at spaces and tabs; single or double quotes keep spaces in an argument. A backslash escapes a space, a tab or a quote outside quotes, and a double quote inside double quotes. Every other backslash stays text, so Windows paths such as `C:\pics\a.png` and `\\server\share` keep their form (`TestSplitLine`).
13. **Command list.** `shellCmd` refers to `commands`, so it joins the list in `init` (an initialization cycle otherwise).

### Other

14. **Secrets.** `config write` reads the JSON from a pipe, so the key never reaches the disk.
15. **EXIF.** With `-exif`, upload turns and mirrors a JPEG as Pillow `exif_transpose` does. Orientations 2, 4, 5 and 7 flip the image, then turn it by 0, 180, 270 and 90 degrees clockwise (`TestExifRotation`, `TestMirror`).
16. **Input caps.** A small file can declare a huge image, and stdin has no size, so the CLI caps both.
17. **Completion.** `completionCmd` is not in `commands`, so the help and the shell do not list it. The scripts follow the Bash manual (Programmable Completion Builtins, Bash Variables, bash-completion FAQ), the zsh manual (Completion System, Completion Widgets, Expansion), and the fish docs (completions, `complete`, wildcards). In fish single quotes, only `\` and `'` need a backslash. `COMP_WORDBREAKS` splits `AA:BB` into three words, and readline replaces only `BB`.
18. **Version.** Release builds set `version` with `-ldflags "-X main.version=vX.Y.Z"`. Else the module version from the build info is used.
19. **Listen before connect (2026-12-13).** `serve` listens first, so a second serve is refused and `serving()` is true while serve connects. A call in that window waits for the serve connect, which is as long as its own connect. If the serve connect fails, `refuseWaiting` answers the queued calls with `frameOther`, and each one connects on its own (`TestServeConnectFailureLetsWaitingCallsFallBack`). To listen after the connect would let a call connect at the same time as serve, and both would then use one link.
20. **Device lock (2026-12-14).** Two programs on one computer can share one BlueZ link to a display, and then each reads the replies of the other. stillboard took the lock file `/run/user/UID/opendisplay-device.lock` (`$XDG_RUNTIME_DIR`; the temp folder on macOS; none on Windows) while it held a link, but the CLI took none. Package `devicelock` now holds that code (from stillboard, with its tests), and `devFlags.find` takes the lock once per process, before the scan, and keeps it until the process ends, so shell, serve and preview hold it while they hold the link. A command that goes through serve takes no lock. While another program holds it, find fails with `errDeviceBusy`. Until 2026-12-20 `devFlags.open` took the lock after the scan, so a busy display cost a 5 s scan first; now the error comes in about 20 ms (`TestFindRefusesBusyBeforeTheScan`). When the connect of serve fails, serve frees the lock before `refuseWaiting`, because the waiting calls then take it at once (`TestServeConnectFailureLetsWaitingCallsFallBack`). Two rules keep the old use working. When this process or one of its parents has the lock file open (read from `/proc`, so Linux only), a parent such as `flock(1)` holds it for this process, so the CLI takes no lock (`TestHoldDeviceLockHeldByParent`). The hardware rules wrap commands in flock. A first version looked only at the open files of the process: the hardware suite then failed in `TestHardwareWriteConfig`, which passes the JSON to the CLI as file 3 and so replaced the lock file that the CLI had from flock. On macOS a flock wrapper gives the busy error. When the lock file cannot be made (no runtime folder, as in a container), the CLI goes on with no lock: the lock guards against another program and must not stop a command that works. The library open path (`ble.OpenWith`) takes no lock: stillboard takes the same file itself, and a second flock in one process on a new open file fails.
21. **Library helpers from stillboard (2026-12-14).** stillboard and the CLI each had a copy of these rules; the library now has one: `UploadOptionsFor` (the upload options of a display config), `DisplayConfig.SupportsZlib` (send a compressed frame), `Found.Rebooted` (the advert reboot flag), `PrepareExact` and `Target.CanvasSize` (the `-exact` path and the canvas size after the rotation), and `Device.Config` (read and parse). `PrepareExact` always uses the ideal palette: for a pure black and white image the measured palettes give the same bytes (`TestPrepareExactMatchesBothPalettes`), so the `-ideal` flag does not change `-exact`.

## Consequences

- Scripts can rely on the exit codes and on stdout that holds only results.

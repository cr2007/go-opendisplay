# Command line

`opendisplay COMMAND` does one thing with a display. `opendisplay help COMMAND` shows the flags and examples of a
command, and so does `-h` at the end of a command. `opendisplay --version` shows the version, as `opendisplay version` does.

- [Find the command](#find-the-command)
- [Select the display](#select-the-display)
- [Send an image](#send-an-image)
- [Save and write the settings](#save-and-write-the-settings)
- [Preview](#preview): tune the picture before you send it
- [Shell](#shell): type many commands on one connection
- [Serve](#serve): keep the connection open for scripts
- [Stop a command](#stop-a-command) and [exit status](#exit-status)
- [Shell completion](#shell-completion)
- [Encryption key (firmware 2.x)](#encryption-key-firmware-2x)

## Find the command

| To do this | Run this |
|---|---|
| List the displays in range | `opendisplay scan` |
| Show the display, power and hardware | `opendisplay info` |
| Send an image | `opendisplay upload -fit cover photo.jpg` |
| See the result as a file, send nothing | `opendisplay upload -dry-run -preview out.png photo.jpg` |
| Tune the image in the terminal, then send it | `opendisplay preview photo.jpg` |
| Beep, to find a display | `opendisplay buzz` |
| Play a melody | `opendisplay buzz -melody "C6/8 E6/8 G6/8 R/16 C7/4"` |
| Make the buzzer quieter (50 is the loudest) | `opendisplay volume -set 10` |
| Save the settings | `opendisplay export-config config.json` |
| Save the settings, never over an old file | `opendisplay backup-config before-update.json` |
| Write the settings | `opendisplay write-config config.json` |
| Restart the display | `opendisplay reboot` |
| Put the display to sleep for 10 minutes | `opendisplay sleep -s 600` |
| Type many commands on one connection | `opendisplay shell` |
| Keep the connection open for other calls | `opendisplay serve` |
| Make a demo status board (800x480), send its exact dots | `opendisplay render-demo board.png`, then `opendisplay upload -exact board.png` |
| Send one raw command | `opendisplay raw -cmd 0043` |

`volume -set` restarts the display.

Firmware 3.x only. To claim a display is to give it a key, so that only a program with this key can use it:

| To do this | Run this |
|---|---|
| Claim a display: type its code, save the new key | `opendisplay claim` |
| Get a new key from the display | `opendisplay rotate-key` |
| Remove the claim | `opendisplay unclaim` |

## Select the display

With one display in range, you need no flag. The CLI looks in this order:

1. `-d ADDRESS`, or `-d NAME` with the name that `scan` shows.
2. The variable `OPENDISPLAY_DEVICE`.
3. The display of your only key file. The CLI starts as soon as that display answers.
4. The only display that answers the scan.

Step 3 needs exactly one key file in the [default folder](#encryption-key-firmware-2x). The CLI waits up to 20 s for that
display. These skip step 3: `claim`, `rotate-key`, `unclaim`, `write-config`, and a command with `-key-file` or
`OPENDISPLAY_KEY_FILE`.

The scan of step 4 takes 5 s. When no display answers in that time, the CLI waits up to 20 s for the first one. When
several displays answer, it lists them and asks for `-d`.

## Send an image

`upload` reads a PNG, JPEG or GIF file. With `-` as the name, it reads the image from stdin (not in the
shell).

- To send only the change, without a flash, see [Partial refresh](partial-refresh.md).
- To draw your own status board, see [Status screens](screen.md).

**Colors.** Some photos have their own color profile, for example Display P3 or Adobe RGB. `upload` converts it, so the
photo keeps its colors. It cannot read table and CMYK profiles: then it leaves the colors as they are and prints one
warning. The [test notes](../icc/testdata/README.md) compare the result with two other programs.

## Save and write the settings

The settings of a display are in one JSON file.

```sh
opendisplay backup-config before-update.json   # stops when the file exists
opendisplay export-config config.json          # replaces the file when it exists
opendisplay write-config config.json           # asks first; -y does not ask
```

**The file holds the encryption key.** Do not share it. On Linux and macOS, only you can read it (mode 0600). On Windows,
keep it in a private folder.

`write-config` needs `-y` when stdin is not a terminal, for example in a script.

### When `write-config` stops

Some settings files do not have all the data that the display has. The most important is the drive data of the panel in
firmware 3.x: without it, the panel can stay blank. So `write-config` first reads the display, and it stops when the
write would delete one of these:

- the drive data of the panel,
- the Find My data,
- data that the CLI does not know.

Then run it again with one of these flags:

| Flag | What it does |
|---|---|
| `-keep` | Copies the missing data from the display into the write. Use this when you are not sure. |
| `-discard` | Deletes the data from the display. |

All other settings come from the file, also the encryption key. A file with no key turns the encryption of a 2.x display
off, with `-keep` too.

`write-config` also prints a warning for each setting in the file that this version does not know, and for each part above
the limit of the display, for example a fifth panel. It does not write those settings.

On firmware 2.x, a settings file with another encryption key changes the key of the display at once. Then `write-config`
prints a warning before the write. After the write, put the new key into the [key file](#encryption-key-firmware-2x). If
the settings file turns the encryption off, delete the key file.

The first key of a 2.x display goes over the air without encryption, together with the Wi-Fi password in the file. Do
this in a place where no other person can listen.

### JSON output

`scan -json` and `info -json` print JSON for scripts. `info -json` never holds the key or the Wi-Fi password.

## Preview

`opendisplay preview photo.jpg` shows the image as the panel will show it. Change a setting, and the image follows in
about 0.1 s.

| Key | What it does |
|---|---|
| arrows | Select a setting and change it |
| the underlined letter of a setting | Go to the setting. For a list, such as the rotation, press it again for the next value: `r` `r` turns the image by 90 degrees |
| `x`, `X` | Reset this setting, reset all |
| `c`, then `1` to `4` | Compare four dither modes, then pick one |
| `z` | Show the dots of the panel 1:1. Shift with an arrow, or `H` `J` `K` `L`, moves the view |
| `s` | Send the image. After a failed connect: connect again. Your settings stay. When the link dropped and the panel settings changed meanwhile, `s` first shows the new image: press it again to send |
| `b` | Beep |
| `enter` | Write a new buzzer volume. This restarts the display |
| `q` | Quit. When a send or a volume write runs, a line then says how it ended |

The settings are in four groups: ink (dither mode, palette), place (fit, rotation), light (exposure, saturation, tone,
gamut) and display (buzzer volume). A line at the bottom explains the selected value. A dot marks a setting that you
changed, and a notch on a bar shows its default.

The first send redraws the whole panel. Later sends change only the dots that differ, when the
[display allows it](partial-refresh.md#which-displays-can-do-it). After 5 such sends, the next one redraws the whole panel.

### Terminals

| Terminal | How the image looks |
|---|---|
| Ghostty, kitty and WezTerm, with 256 colors or more | A real image (kitty graphics) |
| Others, or with `-image blocks` | Colored text blocks, only in the inks of the panel |
| With `NO_COLOR` set | Shade characters |

`-no-motion` turns the animation of the bars off.

## Shell

`opendisplay shell` connects once. Then you type commands without `opendisplay` in front:

```
OD123456> buzz -melody 'C6/8 E6/8'
OD123456> upload photo.png
OD123456> exit
```

- These commands work: `upload`, `buzz`, `volume`, `info`, `reboot`, `sleep`, `raw`, `export-config` and
  `backup-config`, with the same flags as on the command line.
- Quotes keep the spaces of an argument, as in the melody above.
- `help` lists the commands. `exit`, `quit` or Ctrl-D ends the shell.
- Ctrl-C stops the command that runs. At the prompt, it clears the line.
- When the connection drops, or after `reboot` or `sleep`, the shell connects again before the next command that needs
  the display.

**In a script**, send the commands through a pipe, one on each line. The shell then shows no prompt and stops at the first
error or at Ctrl-C:

```sh
printf 'buzz\ninfo\nupload photo.png\n' | opendisplay shell
```

## Serve

Most of the time of a short command is the connect. `serve` keeps the connection open, and other calls use it:

```sh
opendisplay serve &
opendisplay buzz                  # 0.1 s, not 7 to 13 s
opendisplay upload photo.png
```

With `serve`, a changed picture is on the panel in about 3 s:

| How you send the change (`upload -state FILE`) | Time to the new picture |
|---|---|
| One command, no address, several key files or none | 11.6 s |
| One command with `-d ADDRESS`, or with one key file | 7.6 s |
| Through `serve` | 3.3 s |

These are medians of 17, 24 and 16 runs on the [tested display](hardware.md) with firmware 2.27.1. A single command
varies much (6 to 18 s), because the display sends one Bluetooth message each second and the computer misses some.

| Command | While `serve` runs |
|---|---|
| `info`, `upload`, `buzz`, `volume`, `export-config`, `backup-config`, `reboot`, `sleep`, `raw` | Use the connection of `serve`, one at a time |
| `shell`, `preview`, `write-config`, `claim`, `rotate-key`, `unclaim` | Do not start: a second session would break the first one |
| A command for another display | Fails until `serve` stops. On Windows, it connects on its own |

The output and the exit status come back to the call that you made. File names are relative to the folder of that call.
Ctrl-C in the call stops only its command. A lost connection comes back before the next command. `serve` uses its own key,
so `-key-file` in the call has no effect.

### Start it at each login (Linux)

Write this text to `~/.config/systemd/user/opendisplay.service`. Change the path when your program is in another folder:

```ini
[Unit]
Description=Keep the connection to the display open

[Service]
ExecStart=%h/go/bin/opendisplay serve
Restart=on-failure
RestartSec=30

[Install]
WantedBy=default.target
```

Then start it:

```sh
systemctl --user enable --now opendisplay
systemctl --user stop opendisplay      # before write-config, claim, rotate-key, unclaim, shell or preview
```

A service does not read your shell startup files. With several displays, add `-d ADDRESS` to the `ExecStart` line.

`serve` sends one short command each minute, because the display drops a connection that is silent for 2 minutes. It does
not do this for a display on battery that has a deep sleep time. That display goes to sleep, and a command then works
only while it is awake.

### Where the socket is

`serve` and its callers meet at a Unix socket. The first of these that your system has gives the path:

1. The variable `XDG_RUNTIME_DIR`: `$XDG_RUNTIME_DIR/opendisplay.sock`
2. The folder `/run/user/UID`: `/run/user/UID/opendisplay.sock`
3. The temp folder: `opendisplay.sock` in its folder `opendisplay-UID`

So a cron job, which has no `XDG_RUNTIME_DIR`, finds the same `serve`. Only you can use the socket (mode 0600). `serve`
and its callers refuse a folder that is a link, that belongs to another user, or that is open to other users.

A system service often has no `HOME`. Then name the key file with `-key-file` or `OPENDISPLAY_KEY_FILE`, or set `HOME`: without
it, a command cannot look for a key and stops with an error.

## Stop a command

Press Ctrl-C once. The CLI prints a line at once, stops the melody and closes the connection. This can take up to 7 s.
Press Ctrl-C again to quit at once.

SIGTERM (`kill`, `timeout`, `systemctl stop`) does the same, and it also ends a shell or `serve`. So does SIGHUP, which
comes when you close the terminal window or lose the ssh connection. To keep `serve` then, start it with `nohup`. While `claim` waits
for the button, Ctrl-C cancels the claim on the display too.

### When the connection drops

The CLI cannot always know then if the display ran the command. You can run it again: a melody starts again, and an
image takes one more refresh. Two cases need a check first:

- `raw`: check what your frame does.
- `write-config` with another encryption key: correct the key file, or no command opens the display.

[This table](adr/0017-safe-repeats-and-common-ideas.md) shows the second run of each command that changes something.

## Exit status

Results go to stdout. Status lines, such as the upload progress, and errors go to stderr. So a pipe gets only the result.

| Status | Meaning |
|---|---|
| 0 | OK |
| 1 | Error, also when the result cannot be written (a full disk) |
| 2 | Wrong use, for example a flag that does not exist, or `-` as the name of an output file |
| 130 | Stopped with Ctrl-C |
| 141 | The reader of the output ended first, for example `head -1` |
| 143 | Stopped with SIGTERM, or because the terminal closed |

`serve` is different: after Ctrl-C, SIGTERM or SIGHUP it closes the connection and exits with 0, so its systemd unit needs no
extra setting.

The other commands and the shell end by the signal SIGTERM itself. A shell shows this as 143, and systemd marks an unfinished
`Type=oneshot` unit as failed. On Windows, and as process 1 in a container, they exit with the status 143.

## Shell completion

`opendisplay completion bash|zsh|fish` prints a script that completes the commands, flags, values, file names and the
addresses of your key files. Install it for your user:

```sh
# bash (needs bash-completion)
dir=${XDG_DATA_HOME:-$HOME/.local/share}/bash-completion/completions
mkdir -p "$dir" && opendisplay completion bash > "$dir/opendisplay.bash"
# zsh
mkdir -p ~/.zfunc && opendisplay completion zsh > ~/.zfunc/_opendisplay
# fish
opendisplay completion fish > ~/.config/fish/completions/opendisplay.fish
```

For zsh, put `fpath=(~/.zfunc $fpath)` in `~/.zshrc` before `autoload -Uz compinit && compinit`.

## Encryption key (firmware 2.x)

A display with encryption needs its key: 16 bytes, written as 32 hex characters. Save it in a file that only you can
read (mode 0600):

| System | File |
|---|---|
| Linux and Windows | `~/.config/go-opendisplay/keys/AABBCCDDEEFF.key`, the address of the display in capitals, without colons |
| macOS | `~/.config/go-opendisplay/keys/<UUID>.key`, the UUID that `scan` shows, in capitals and with its dashes |

macOS hides the address of a display and gives a UUID in its place. There, `-d` takes the UUID or the name.

When the key is missing, the error shows the exact file name. To use another file, pass `-key-file FILE` or set
`OPENDISPLAY_KEY_FILE`. The CLI never prints the key.

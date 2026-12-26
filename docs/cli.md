# Command line

## Commands

```sh
opendisplay scan                                  # list the displays in range
opendisplay info                                  # device, display, power and hardware
opendisplay upload -fit cover photo.jpg           # send an image
opendisplay upload -dry-run -preview out.png photo.jpg
opendisplay buzz                                  # one short beep, to find a display
opendisplay buzz -melody "C6/8 E6/8 G6/8 R/16 C7/4"
opendisplay volume -set 10                        # quieter buzzer (50 is the loudest); restarts the display
opendisplay export-config config.json
opendisplay backup-config before-update.json       # the same file, but never over an old one
opendisplay write-config config.json
opendisplay claim                                 # firmware 3.x: claim, type the code, save the key
opendisplay rotate-key                            # firmware 3.x: a new key from the display
opendisplay unclaim                               # firmware 3.x: remove the claim
opendisplay completion bash                       # print a shell completion script
opendisplay reboot
opendisplay sleep -s 600
opendisplay raw -cmd 0043
opendisplay shell                                 # connect once, then type commands
opendisplay serve                                 # hold the link; later calls use it
opendisplay preview photo.jpg                     # tune the dither in a terminal UI, then send
opendisplay render-demo board.png                 # a 1-bit status board, no browser
opendisplay upload -exact board.png               # send its pixels unchanged
```

Run `opendisplay help COMMAND` to see the flags and examples of a command.

The display is `-d ADDRESS` (or an advertised name), else `$OPENDISPLAY_DEVICE`, else the only
display that answers the scan. The scan takes 5 s; when no display answers in that time, it waits up to
20 s for the first one. When several displays answer, the CLI lists them and asks for `-d`.

Results go to stdout and status goes to stderr. On a terminal, one status line shows the stage
and the upload progress. Exit status: 0 ok, 1 error, 2 usage error, 130 interrupted (Ctrl-C).
Ctrl-C during an upload closes the link. The first Ctrl-C prints `stopping (press Ctrl-C again to quit at once)` at once, then
the CLI stops the melody and closes the link, which can take up to 5 s. A second Ctrl-C quits at once.
SIGTERM (`kill`, `timeout`, `systemctl stop`) stops the command in the same way, ends a
shell or `serve`, and prints `stopping (send SIGTERM again to quit at once)`. A second
SIGTERM or Ctrl-C quits at once. After the link is closed, `serve` exits 0, so its systemd
unit needs no extra setting. Each other command and the shell end by SIGTERM: a shell shows
status 143, and systemd marks an unfinished `Type=oneshot` unit as failed. On Windows, and
as PID 1 in a container, they exit with status 143 instead.
Ctrl-C while `claim` waits for the button hold sends ABORT and ends the command.

## JSON, input and color profiles

`scan -json` and `info -json` print JSON. `info -json` never holds the key or the Wi-Fi password.
`upload` reads stdin for the IMAGE `-`. `write-config` asks before it writes; when stdin is not
a terminal, pass `-y`.

`write-config` first reads the settings of the display. It stops when the display has packets that
the file does not have and that the CLI only copies: the drive data of the panel (firmware 3.x), Find
My, and packets it does not know. A panel can stay blank without its drive data. Pass `-keep` to copy
these packets from the display, or `-discard` to delete them.

`upload` converts an embedded ICC profile (PNG iCCP, JPEG APP2) to sRGB before it dithers, as
py-opendisplay does. A Display P3, Adobe RGB or ProPhoto photo keeps its colors. The converter
reads RGB matrix and curve profiles. For another kind (lookup table, CMYK), it keeps the pixels
and prints one warning line. It skips a profile whose description names sRGB. The output equals
LittleCMS 2.19 without optimization, and it is within 1 code value of Pillow 13.0.0 with default
flags. See `icc/testdata/README.md`.

## Partial refresh and status screens

See [partial-refresh.md](partial-refresh.md) and [screen.md](screen.md).

## Shell

`opendisplay shell` connects once, reads the config once and shows a prompt with the display
name, for example `OD123456> `. Type `upload`, `buzz`, `volume`, `info`, `reboot`, `sleep`, `raw` or
`export-config` or `backup-config` with the same flags as on the command line. They run on the same link.
Quotes keep spaces in an argument: `buzz -melody 'C6/8 E6/8'`. Type `help`, `help COMMAND`,
`exit` or `quit`, or press Ctrl-D to exit.

Ctrl-C stops the command that runs and returns to the prompt. At the prompt, Ctrl-C clears
the line. When the link drops, the shell prints `Link lost. Reconnecting.` and connects again
before the next command. After `reboot` or `sleep` it connects again only when a command needs
the display.

With no terminal on stdin, the shell reads one command per line, shows no prompt and stops at
the first error:

```sh
printf 'buzz\ninfo\nupload photo.png\n' | opendisplay shell
```

## Preview

`opendisplay preview IMAGE` connects, then shows the image as the panel will show it. The right
column holds the settings in four groups: ink (dither mode, palette), place (fit, rotation), light
(exposure, saturation, tone, gamut) and display (the buzzer volume). Arrows choose and change, and
the underlined letter of a name goes to it: `r` `r` turns the image by 90 degrees. A line at the
bottom explains the selected value. A dot marks a setting that differs from its default, and a notch
shows the default on its bar. `x` resets the setting, `X` resets all. The image follows about 0.1 s
after the last change. `c` shows four dither modes side by side, and `1` to `4` picks
one. `z` shows the panel pixels 1:1, one pixel in each half cell; shift with an arrow, or `H J K L`,
pans. `s` sends the frame. The first send is a full refresh. Later sends change only the pixels that
differ, as a partial refresh with no flash, when the display allows it. `b` beeps. A new volume
waits for enter, because it restarts the display.

Images use kitty graphics (Unicode placeholders) in Ghostty, kitty and WezTerm when the terminal
has 256 colours or more, and coloured text blocks elsewhere; `-image blocks` forces the blocks. A text block shows only
the inks of the panel, never a blend: the frame is scaled to the cells and dithered again with the
same mode, so the tones stay.
With `NO_COLOR` set, the image shows as shade glyphs. `-no-motion` turns the bar animations off;
a slow dither still shows a busy text.

## Serve

`opendisplay serve` connects once and holds the link. Then it waits on a Unix socket:
`$XDG_RUNTIME_DIR/opendisplay.sock`, else `/run/user/UID/opendisplay.sock`, else `opendisplay.sock` in the
folder `opendisplay-UID` of the temp folder. So a cron job finds the same serve. The socket has mode 0600. serve and its callers refuse a folder that is a link, belongs to another
user or is open to other users.
While it runs, `info`, `upload`, `buzz`, `volume`, `export-config`, `backup-config`, `reboot`, `sleep` and `raw`
in other terminals or scripts use its link. They skip the connect. `serve` holds the device lock, so a
command for another display (`-d` or `$OPENDISPLAY_DEVICE`) fails until `serve` stops. Windows has no
device lock: there the command connects on its own.

```sh
opendisplay serve &
opendisplay buzz                  # 0.1 s, not 7 to 13 s
opendisplay upload photo.png
```

Commands run one at a time, in the folder of the caller. Output, the status line and the exit
code come back to the caller. Ctrl-C in the caller stops its command. Ctrl-C in serve stops
serve. A lost link connects again before the next command, as in the shell. `shell` and
`write-config`, `claim`, `rotate-key` and `unclaim` refuse to start while serve runs, because a second session breaks the session of
serve.

## Shell completion

`opendisplay completion bash|zsh|fish` prints a completion script. It completes the commands,
the flags, the flag values, image and JSON files, and the addresses of the key files. Install it
for one user:

```sh
# bash (needs bash-completion)
dir=${XDG_DATA_HOME:-$HOME/.local/share}/bash-completion/completions
mkdir -p "$dir" && opendisplay completion bash > "$dir/opendisplay.bash"
# zsh: write it to a directory in $fpath, then run compinit
mkdir -p ~/.zfunc && opendisplay completion zsh > ~/.zfunc/_opendisplay
# fish
opendisplay completion fish > ~/.config/fish/completions/opendisplay.fish
```

For zsh, put `fpath=(~/.zfunc $fpath)` in `~/.zshrc` before `autoload -Uz compinit && compinit`.

## Encryption key (firmware 2.x)

Put the 16-byte key as 32 hex characters in
`~/.config/go-opendisplay/keys/<MAC without colons>.key`, mode 0600, or pass `-key-file`.
The CLI never prints the key. An exported config holds the key, so `export-config`
and `backup-config` write it with mode 0600.
On macOS, CoreBluetooth hides the MAC: `scan` shows a UUID instead, and the key file name is
that UUID in capitals, with its dashes (`keys/<UUID>.key`). The hint of a missing key shows the
exact name. `-d` takes the UUID or the display name.

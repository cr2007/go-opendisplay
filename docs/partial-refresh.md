# Partial refresh

A normal upload redraws the whole panel, and the panel flashes. A partial refresh changes only the dots that are
different, with no flash. Use it for a screen that changes often, such as a clock or a dashboard.

<img src="img/partial-refresh.png" width="640" alt="Two status screens that differ in one digit. The change is 189 bytes, the full picture 2,839 bytes.">

## Use it

Add `-state FILE` to each upload. FILE can have any name, but `upload` refuses a file with other content.

```sh
opendisplay upload -state screen.state dashboard.png
```

FILE is the memory of the CLI: it holds a copy of the picture that the panel shows. The CLI makes FILE at the first
upload and updates it at each later one. Use one FILE for each display.

## What each upload sends

You run the same command each time. The CLI compares the new picture with FILE and selects one of these:

| Situation | What the display gets |
|---|---|
| First upload with FILE | The full picture |
| The picture changed | Only the change, with no flash |
| The picture is the same | Nothing |
| 5 partial refreshes came before this upload | The full picture, also when it is the same. This [cleans the panel](#clean-the-panel) |
| The display restarted, or got a new volume or config | The full picture, also when it is the same ([one exception](#questions)) |
| The display cannot do it ([which can](#which-displays-can-do-it)) | The full picture each time |

| On the tested display, through [`serve`](cli.md#serve) | Time |
|---|---|
| Full picture | 6.3 s |
| Partial refresh | 3.7 s |
| Unchanged picture | 0.2 s |

Without `serve`, each upload also needs the time to connect.

## Which displays can do it

The display needs a black and white panel, and two lines of `opendisplay info` must be right:

| Line | Value |
|---|---|
| `Transmission` | The list has `pipe write`, the fast upload method of the firmware |
| `Partial update` | `region`: the display gets only the changed box, as in the picture above. `full frame only`: it gets the whole panel, but still with no flash. The tested display is of this kind |

## Keep FILE correct

The display cannot tell the CLI what it shows. So the CLI trusts FILE, and FILE is wrong after an upload that did not use
it: from another program, or from `upload` without `-state`.

| Next picture | What happens |
|---|---|
| Different from FILE | The display sees the mismatch and refuses the change. The CLI then sends the full picture. |
| Equal to FILE | **The CLI sends nothing, and the panel keeps the wrong picture.** |

To prevent the second case, do one of these:

- Delete FILE after an upload that did not use it.
- Add `-verify`. The display then checks what it shows, and gets the full picture when it shows something else. On the
  tested display, which can check only with the whole panel, an unchanged upload without `serve` then takes 17 to 20 s
  in place of 11 s.

A stopped upload does no harm: FILE is empty while a picture goes out, so the next upload sends the full picture.

## Clean the panel

Each partial refresh makes the black a little weaker and leaves a trace of the old picture, called a ghost. A long row
of partial refreshes leaves a ghost that the next full refresh does not remove completely. So the CLI sends a full
picture after 5 partial refreshes in a row.

Use `-full-after N` to change the 5. With 0, the CLI never does this.

A webcam test on the tested display gave these numbers:

| Partial refreshes in a row | Ghost after the next full refresh |
|---|---|
| 2 | about 1 percent |
| 10 | about 3 percent |

The black was 6 to 12 percent weaker after partial refreshes.

## Questions

**The same picture goes out in full again after a restart. Why?** The panel shows the start screen after a restart, and
some firmware versions show it after a new volume or config. The display reports this for up to 60 s after the next
connect, so a quick second upload can also go in full.

**The start screen stays after a restart. Why?** The display reports a restart only until the next connect. When `info` or
another program connects first, the CLI does not know of the restart, and it sends nothing for an unchanged picture. Use
`-verify`, or delete FILE.

**Can the Python program use FILE?** Yes. It has the format of py-opendisplay.

**How do I use it from Go?** Call `Device.Update` in place of `Device.Send`, and keep an `imaging.PartialState`. The
[design record](adr/0007-partial-refresh-and-frame-state.md) has the rules and their tests.

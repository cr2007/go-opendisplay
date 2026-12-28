# Status screens

The `screen` package draws black and white status screens: text, values, lists, progress bars and frames. It needs no
browser. Use it for a dashboard on a 1-bit display.

<img src="img/screen-example.png" width="444" alt="A small status screen with three values in dotted frames and a progress bar below them.">

## Try it from the command line

`render-demo` writes a demo board as a PNG file. `upload -exact` sends its dots as they are, with no fit, no resize and no
dither:

```sh
opendisplay render-demo board.png
opendisplay upload -exact board.png
```

The demo board needs a panel of 800x480. `-exact` takes any PNG of pure black and white in the size of the panel. It also
works with
[`-state`](partial-refresh.md), so that only the change goes to the display.

## Draw a screen in Go

This program draws the picture above:

```go
package main

import (
	"image"
	"image/png"
	"log"
	"os"

	"github.com/cr2007/go-opendisplay/screen"
)

func main() {
	c := screen.NewSize(296, 128, false) // false: black on white
	area := c.FullView("", "")           // the space inside the margins

	// Three cards in a row, each with a value and its label.
	row := image.Rect(area.Min.X, area.Min.Y, area.Max.X, area.Min.Y+52)
	cards := screen.Columns(row, 3, screen.GapSmall)
	for i, v := range [][2]string{{"42", "Open PRs"}, {"98%", "Checks"}, {"3.2", "Release"}} {
		r := cards[i]
		c.DottedFrame(r)
		c.Text(r.Min.X+8, r.Min.Y+4, screen.ValueSmall, v[0])
		c.Text(r.Min.X+8, r.Max.Y-4-screen.LabelSmall.LineHeight, screen.LabelSmall, v[1])
	}
	c.ProgressBar(area.Min.X, row.Max.Y+screen.GapSmall, area.Dx(), "Launch checklist", "75%", 75, 2)

	f, err := os.Create("status.png")
	if err != nil {
		log.Fatal(err)
	}
	if err := png.Encode(f, c); err != nil {
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
}
```

To send the canvas from Go, use `opendisplay.PrepareExact` in place of `Prepare`: it keeps each dot as it is.

`screen.New` makes a canvas of 800x480. The [package reference](https://pkg.go.dev/github.com/cr2007/go-opendisplay/screen)
lists every function.

## What it can draw

| Part | Function |
|---|---|
| A page with a title bar | `FullView` |
| Four pages in one | `Mashup2x2`, `Quadrant` |
| Columns | `Columns` |
| Text, large values and labels | `Text` with a `Style`, for example `ValueLarge` or `LabelSmall` |
| A list item, a progress bar | `Item`, `ProgressBar` |
| Lines and frames | `Rule`, `Divider`, `DottedFrame`, `StrokeRounded` |
| Grey as a pattern of dots | `Fill` |
| White on black | `true` as the last value of `New` or `NewSize` |

**Other letters.** A `Style` can have more than one font: when the first font does not have a letter, the next one draws
it. `screen.NewFont` loads TTF and OTF files, and `screen.NewFonts` loads TTC and OTC files.
A bad font file gives an error, not a panic.
[ADR 16](adr/0016-font-fallback.md) has the rules.

## Where the look comes from

The screens follow the rules of the [TRMNL framework](https://github.com/usetrmnl/trmnl-framework) 3.4.7: its grey
patterns, frames, pixel fonts and spaces. The framework draws with a browser. This package makes almost the same dots
without one.

A test compares the demo board with the browser picture of the framework, turned into pure black and white at 50 percent
(`go test ./screen -run Reference -v`):

| Part of the picture | Dots that differ, of 384,000 |
|---|---|
| Text in the pixel fonts | 0 |
| Grey patterns | 6 |
| Frames | 9 |
| Text in the font Inter | 1,163 |

The 15 dots in patterns and frames are at the corners of boxes. Inter differs because the browser smooths its letters
and changes their shape with the size. This package does not.

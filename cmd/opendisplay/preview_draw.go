package main

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

// spring is a critically damped spring: it reaches its target with no
// overshoot. Bars in the preview follow it.
type spring struct{ x, v float64 }

// step moves s toward target by dt seconds (closed form, so a slow frame
// cannot overshoot). It reports false once s is at rest on target.
func (s *spring) step(target, omega, dt float64) bool {
	d := s.x - target
	if math.Abs(d) < 1e-3 && math.Abs(s.v) < 1e-2 {
		s.x, s.v = target, 0
		return false
	}
	c := s.v + omega*d
	e := math.Exp(-omega * dt)
	s.x = target + (d+c*dt)*e
	s.v = (s.v - omega*c*dt) * e
	return true
}

// fitCells is the largest cols x rows box with the aspect of a w x h image,
// for cells aspect times as high as wide.
func fitCells(w, h, maxCols, maxRows int, aspect float64) (cols, rows int) {
	if w <= 0 || h <= 0 || maxCols <= 0 || maxRows <= 0 {
		return 0, 0
	}
	cols = maxCols
	rows = int(float64(h) / float64(w) * float64(cols) / aspect)
	if rows > maxRows {
		rows = maxRows
		cols = int(float64(w) / float64(h) * float64(rows) * aspect)
	}
	return cols, rows
}

// halfBlocks draws img in cols x rows cells. A cell is "▀" with the upper
// pixel as foreground and the lower one as background. Each pixel is the
// mean of the source area, so a dither pattern shows as the tone it makes.
func halfBlocks(img image.Image, cols, rows int) []string {
	b := img.Bounds()
	px := func(cx, cy int) (r, g, bl uint32) { // mean of pixel (cx, cy) of a cols x 2rows grid
		x0, x1 := b.Min.X+cx*b.Dx()/cols, b.Min.X+(cx+1)*b.Dx()/cols
		y0, y1 := b.Min.Y+cy*b.Dy()/(2*rows), b.Min.Y+(cy+1)*b.Dy()/(2*rows)
		x1, y1 = max(x1, x0+1), max(y1, y0+1)
		var n uint32
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				cr, cg, cb, _ := img.At(x, y).RGBA()
				r, g, bl, n = r+cr>>8, g+cg>>8, bl+cb>>8, n+1
			}
		}
		return r / n, g / n, bl / n
	}
	lines := make([]string, rows)
	var sb strings.Builder
	for y := range rows {
		sb.Reset()
		for x := range cols {
			tr, tg, tb := px(x, 2*y)
			br, bg, bb := px(x, 2*y+1)
			fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", tr, tg, tb, br, bg, bb)
		}
		sb.WriteString(ansi.ResetStyle)
		lines[y] = sb.String()
	}
	return lines
}

// kittyCells is the text of a kitty image placed by Unicode placeholders.
// The id is the 256-colour foreground, which survives a 256-colour profile.
// Every cell carries both marks, so a clipped cell keeps its part.
func kittyCells(id, cols, rows int) []string {
	lines := make([]string, rows)
	var sb strings.Builder
	for r := range rows {
		sb.Reset()
		fmt.Fprintf(&sb, "\x1b[38;5;%dm", id)
		for c := range cols {
			sb.WriteRune(kitty.Placeholder)
			sb.WriteRune(kitty.Diacritic(r))
			sb.WriteRune(kitty.Diacritic(c))
		}
		sb.WriteString(ansi.ResetStyle)
		lines[r] = sb.String()
	}
	return lines
}

// kittyTransmit sends img as image id for a virtual placement of cols x rows.
func kittyTransmit(id int, img image.Image, cols, rows int) (string, error) {
	var b bytes.Buffer
	err := kitty.EncodeGraphics(&b, img, &kitty.Options{
		ID: id, Action: kitty.TransmitAndPut, Transmission: kitty.Direct, Format: kitty.PNG,
		VirtualPlacement: true, Columns: cols, Rows: rows, Quiet: 2, Chunk: true,
	})
	return b.String(), err
}

// kittyDelete frees image id and its data.
func kittyDelete(id int) string {
	return ansi.KittyGraphics(nil, "a=d", "d=I", fmt.Sprintf("i=%d", id), "q=2")
}

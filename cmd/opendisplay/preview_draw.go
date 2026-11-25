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
	lines := make([]string, rows)
	var sb strings.Builder
	for y := range rows {
		sb.Reset()
		for x := range cols {
			tr, tg, tb := mean(img, cols, 2*rows, x, 2*y)
			br, bg, bb := mean(img, cols, 2*rows, x, 2*y+1)
			fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", tr, tg, tb, br, bg, bb)
		}
		sb.WriteString(ansi.ResetStyle)
		lines[y] = sb.String()
	}
	return lines
}

// mean is the mean colour of cell (cx, cy) when img is cut into a cols x rows grid.
func mean(img image.Image, cols, rows, cx, cy int) (r, g, b uint32) {
	bd := img.Bounds()
	x0, x1 := bd.Min.X+cx*bd.Dx()/cols, bd.Min.X+(cx+1)*bd.Dx()/cols
	y0, y1 := bd.Min.Y+cy*bd.Dy()/rows, bd.Min.Y+(cy+1)*bd.Dy()/rows
	x1, y1 = max(x1, x0+1), max(y1, y0+1)
	var n uint32
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			r, g, b, n = r+cr>>8, g+cg>>8, b+cb>>8, n+1
		}
	}
	return r / n, g / n, b / n
}

// shades draws img in cols x rows cells of shade glyphs, for a terminal with
// no colour. The glyph of a cell follows the light of its area: on a dark
// background a light area is a dense glyph, on a light background a sparse one.
func shades(img image.Image, cols, rows int, light bool) []string {
	ramp := []rune(" ░▒▓█")
	lines := make([]string, rows)
	for y := range rows {
		line := make([]rune, cols)
		for x := range cols {
			r, g, b := mean(img, cols, rows, x, y)
			l := (2126*r + 7152*g + 722*b) / 10000 // Rec. 709 luma, 0..255; integers keep it exact on every CPU
			i := (l*4 + 127) / 255
			if light {
				i = 4 - i
			}
			line[x] = ramp[i]
		}
		lines[y] = string(line)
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

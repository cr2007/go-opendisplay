package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"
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
// pixel as foreground and the lower one as background, each in a real ink.
func halfBlocks(img *image.RGBA, cols, rows int) []string {
	lines := make([]string, rows)
	var sb strings.Builder
	for y := range rows {
		sb.Reset()
		for x := range cols {
			t, b := inkOf(img, cols, 2*rows, x, 2*y), inkOf(img, cols, 2*rows, x, 2*y+1)
			fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", t.R, t.G, t.B, b.R, b.G, b.B)
		}
		sb.WriteString(ansi.ResetStyle)
		lines[y] = sb.String()
	}
	return lines
}

// inkOf is the ink that covers most of cell (cx, cy) when img is cut into a
// cols x rows grid. The panel shows inks only, so a cell shows one ink, not a blend.
func inkOf(img *image.RGBA, cols, rows, cx, cy int) color.RGBA {
	bd := img.Bounds()
	x0, x1 := bd.Min.X+cx*bd.Dx()/cols, bd.Min.X+(cx+1)*bd.Dx()/cols
	y0, y1 := bd.Min.Y+cy*bd.Dy()/rows, bd.Min.Y+(cy+1)*bd.Dy()/rows
	x1, y1 = max(x1, x0+1), max(y1, y0+1)
	var inks [16]color.RGBA // a panel has 16 inks at most
	var n [16]int
	k, best := 0, 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			i := 0
			for i < k && inks[i] != c {
				i++
			}
			if i == len(inks) {
				continue
			}
			if i == k {
				inks[k], k = c, k+1
			}
			if n[i]++; n[i] > n[best] {
				best = i
			}
		}
	}
	return inks[best]
}

// shades draws img in cols x rows cells of shade glyphs, for a terminal with
// no colour. The glyph of a cell follows the light of its ink: on a dark
// background a light area is a dense glyph, on a light background a sparse one.
func shades(img *image.RGBA, cols, rows int, light bool) []string {
	ramp := []rune(" ░▒▓█")
	lines := make([]string, rows)
	for y := range rows {
		line := make([]rune, cols)
		for x := range cols {
			c := inkOf(img, cols, rows, x, y)
			r, g, b := uint32(c.R), uint32(c.G), uint32(c.B)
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

package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
)

type spring struct{ x, v float64 }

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

func fitCells(w, h, maxCols, maxRows int, aspect float64) (cols, rows int) {
	noRoom := w <= 0 || h <= 0 || maxCols <= 0 || maxRows <= 0
	if noRoom {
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

func cellPixels(f *frame, t opendisplay.Target, crop image.Rectangle, cols, rows int) (*image.RGBA, error) {
	img := f.view.SubImage(crop).(*image.RGBA)
	if crop.Dx() == cols && crop.Dy() == 2*rows {
		return img, nil
	}
	t.Width, t.Height, t.Rotation = cols, 2*rows, 0
	o := opendisplay.PrepareOptions{Dither: dither.DefaultOptions(), Fit: imaging.FitStretch, Ideal: f.opts.Ideal}
	o.Dither.Mode = f.opts.Dither.Mode
	_, idx, err := opendisplay.Prepare(img, t, o)
	if err != nil {
		return nil, err
	}
	return opendisplay.Preview(idx, t, 0)
}

func halfBlocks(img *image.RGBA) []string {
	b := img.Bounds()
	lines := make([]string, b.Dy()/2)
	var sb strings.Builder
	for y := range lines {
		sb.Reset()
		for x := b.Min.X; x < b.Max.X; x++ {
			t, u := img.RGBAAt(x, b.Min.Y+2*y), img.RGBAAt(x, b.Min.Y+2*y+1)
			fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", t.R, t.G, t.B, u.R, u.G, u.B)
		}
		sb.WriteString(ansi.ResetStyle)
		lines[y] = sb.String()
	}
	return lines
}

func shades(img *image.RGBA, light bool) []string {
	ramp := []rune(" ░▒▓█")
	b := img.Bounds()
	lines := make([]string, b.Dy()/2)
	for y := range lines {
		line := make([]rune, 0, b.Dx())
		for x := b.Min.X; x < b.Max.X; x++ {
			l := luma(img.RGBAAt(x, b.Min.Y+2*y)) + luma(img.RGBAAt(x, b.Min.Y+2*y+1))
			i := (l*4 + 255) / 510
			if light {
				i = 4 - i
			}
			line = append(line, ramp[i])
		}
		lines[y] = string(line)
	}
	return lines
}

func luma(c color.RGBA) int { return (2126*int(c.R) + 7152*int(c.G) + 722*int(c.B)) / 10000 }

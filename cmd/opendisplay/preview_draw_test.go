package main

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi/kitty"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/dither"
)

func TestSpringSettles(t *testing.T) {
	var s spring
	steps, peak, at95 := 0, 0.0, 0
	for s.step(1, 30, 1.0/60) {
		steps++
		peak = max(peak, s.x)
		if at95 == 0 && s.x >= 0.95 {
			at95 = steps
		}
	}
	notAtRest := peak > 1 || s.x != 1 || s.v != 0
	if notAtRest {
		t.Fatalf("peak %.4f, end x %.4f v %.4f", peak, s.x, s.v)
	}
	wrongPace := at95 < 9 || at95 > 11 || steps > 30
	if wrongPace {
		t.Fatalf("95 percent at frame %d (want 10: 167 ms), rest at frame %d (want 30 or less)", at95, steps)
	}
}

func TestFitCells(t *testing.T) {
	for _, c := range []struct {
		w, h, maxC, maxR int
		aspect           float64
		cols, rows       int
	}{
		{800, 480, 100, 100, 2, 100, 30},
		{800, 480, 200, 30, 2, 100, 30},
		{480, 800, 100, 40, 2, 48, 40},
		{800, 480, 0, 10, 2, 0, 0},
	} {
		cols, rows := fitCells(c.w, c.h, c.maxC, c.maxR, c.aspect)
		if cols != c.cols || rows != c.rows {
			t.Errorf("fitCells(%d, %d, %d, %d) = %d, %d; want %d, %d", c.w, c.h, c.maxC, c.maxR, cols, rows, c.cols, c.rows)
		}
	}
}

func TestHalfBlocks(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1, 2))
	img.Set(0, 0, color.Black)
	img.Set(0, 1, color.White)
	lines := halfBlocks(img)
	wrongHalfBlock := len(lines) != 1 || !strings.Contains(lines[0], "38;2;0;0;0") || !strings.Contains(lines[0], "48;2;255;255;255") ||
		!strings.Contains(lines[0], "▀")
	if wrongHalfBlock {
		t.Fatalf("%q", lines)
	}
}

func TestCellPixelsKeepTone(t *testing.T) {
	grey := image.NewRGBA(image.Rect(0, 0, 800, 480))
	for i := range grey.Pix {
		grey.Pix[i] = 0x80
		if i%4 == 3 {
			grey.Pix[i] = 0xff
		}
	}
	mono := opendisplay.Target{Width: 800, Height: 480, PanelIC: -1}
	f, err := prepareFrame(grey, mono, opendisplay.PrepareOptions{Dither: dither.DefaultOptions()})
	if err != nil {
		t.Fatal(err)
	}
	px, err := cellPixels(f, mono, f.view.Bounds(), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if px.Bounds() != image.Rect(0, 0, 80, 48) {
		t.Fatalf("pixels %v, want 80 x 48", px.Bounds())
	}
	inks := map[color.RGBA]bool{}
	for _, c := range f.idx.Palette {
		inks[color.RGBAModel.Convert(c).(color.RGBA)] = true
	}
	black := 0
	for y := range 48 {
		for x := range 80 {
			if !inks[px.RGBAAt(x, y)] {
				t.Fatalf("pixel %v is not a panel ink", px.RGBAAt(x, y))
			}
			if px.RGBAAt(x, y).R < 128 {
				black++
			}
		}
	}
	if frac := float64(black) / (80 * 48); frac < 0.35 || frac > 0.65 {
		t.Fatalf("%.0f%% black at cell size, want about 50%%", frac*100)
	}
}

func TestKittyCells(t *testing.T) {
	lines := kittyCells(7, 3, 2)
	if len(lines) != 2 {
		t.Fatalf("%d lines", len(lines))
	}
	for r, l := range lines {
		if n := strings.Count(l, string(kitty.Placeholder)); n != 3 {
			t.Fatalf("row %d: %d placeholders", r, n)
		}
		if !strings.Contains(l, "38;5;7m") || !strings.Contains(l, string([]rune{kitty.Placeholder, kitty.Diacritic(r), kitty.Diacritic(2)})) {
			t.Fatalf("row %d: %q", r, l)
		}
	}
}

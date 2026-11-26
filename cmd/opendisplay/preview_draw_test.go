package main

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi/kitty"
)

// A critically damped spring reaches its target without overshoot.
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
	if peak > 1 || s.x != 1 || s.v != 0 {
		t.Fatalf("peak %.4f, end x %.4f v %.4f", peak, s.x, s.v)
	}
	if at95 < 9 || at95 > 11 || steps > 30 {
		t.Fatalf("95 percent at frame %d (want 10: 167 ms), rest at frame %d (want 30 or less)", at95, steps)
	}
}

func TestFitCells(t *testing.T) {
	for _, c := range []struct {
		w, h, maxC, maxR int
		aspect           float64
		cols, rows       int
	}{
		{800, 480, 100, 100, 2, 100, 30}, // width limits: 480/800*100/2
		{800, 480, 200, 30, 2, 100, 30},  // height limits
		{480, 800, 100, 40, 2, 48, 40},
		{800, 480, 0, 10, 2, 0, 0},
	} {
		cols, rows := fitCells(c.w, c.h, c.maxC, c.maxR, c.aspect)
		if cols != c.cols || rows != c.rows {
			t.Errorf("fitCells(%d, %d, %d, %d) = %d, %d; want %d, %d", c.w, c.h, c.maxC, c.maxR, cols, rows, c.cols, c.rows)
		}
	}
}

// One cell shows two pixels: the top one in the foreground, the bottom one in the background.
func TestHalfBlocks(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.Black)
	img.Set(1, 0, color.Black)
	img.Set(0, 1, color.White)
	img.Set(1, 1, color.White)
	lines := halfBlocks(img, 1, 1)
	if len(lines) != 1 || !strings.Contains(lines[0], "38;2;0;0;0") || !strings.Contains(lines[0], "48;2;255;255;255") ||
		!strings.Contains(lines[0], "▀") {
		t.Fatalf("%q", lines)
	}
	// A black and white checker stays black or white: the panel has no grey ink.
	chk := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			if (x+y)%2 == 0 {
				chk.Set(x, y, color.White)
			} else {
				chk.Set(x, y, color.Black)
			}
		}
	}
	if l := halfBlocks(chk, 1, 1); strings.Contains(l[0], "127;127;127") {
		t.Fatalf("checker drawn as grey: %q", l)
	}
}

// A cell takes the ink that covers most of its area, never a blend of inks.
func TestInkOfTakesTheMostCommonInk(t *testing.T) {
	red, white := color.RGBA{255, 0, 0, 255}, color.RGBA{255, 255, 255, 255}
	img := image.NewRGBA(image.Rect(0, 0, 3, 1))
	img.Set(0, 0, red)
	img.Set(1, 0, white)
	img.Set(2, 0, white)
	if got := inkOf(img, 1, 1, 0, 0); got != white {
		t.Fatalf("ink %v, want white", got)
	}
}

// Every placeholder cell carries the row and the column marks, so a clipped cell keeps its part.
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

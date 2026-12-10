package screen

import (
	"bytes"
	"image"
	"math/rand/v2"
	"testing"
)

func (c *Canvas) paintOracle(area image.Rectangle, g Gray, origin image.Point, clip image.Rectangle, radius int) {
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if inRounded(clip, radius, x, y) {
				c.set(x, y, g.Ink(x-origin.X, y-origin.Y))
			}
		}
	}
}

func randRect(r *rand.Rand, w, h int) image.Rectangle {
	x, y := r.IntN(w+40)-20, r.IntN(h+40)-20
	return image.Rect(x, y, x+r.IntN(w), y+r.IntN(h))
}

func TestPaintMatchesOracle(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 3000 {
		w, h := 1+r.IntN(80), 1+r.IntN(60)
		a, b := NewSize(w, h, i%2 == 0), NewSize(w, h, i%2 == 0)
		if i%3 == 0 {
			a.clip = randRect(r, w, h)
			b.clip = a.clip
		}
		for range 3 {
			area, clip := randRect(r, w, h), randRect(r, w, h)
			if i%2 == 1 {
				clip = area
			}
			g, radius := Gray(r.IntN(int(Checker)+1)), r.IntN(30)-3
			origin := image.Pt(r.IntN(50)-25, r.IntN(50)-25)
			a.paint(area, g, origin, clip, radius)
			b.paintOracle(area, g, origin, clip, radius)
		}
		if !bytes.Equal(a.Pix, b.Pix) {
			t.Fatalf("case %d: paint differs from the oracle", i)
		}
	}
}

func TestSpanMatchesInRounded(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for i := range 20000 {
		rect, radius := randRect(r, 70, 70), r.IntN(50)-5
		for y := rect.Min.Y - 2; y < rect.Max.Y+2; y++ {
			x0, x1 := span(rect, radius, y)
			for x := rect.Min.X - 2; x < rect.Max.X+2; x++ {
				if got, want := x >= x0 && x < x1, inRounded(rect, radius, x, y); got != want {
					t.Fatalf("case %d %v radius %d at (%d,%d): span %v, inRounded %v", i, rect, radius, x, y, got, want)
				}
			}
		}
	}
}

func TestStrokeMatchesOracle(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for i := range 3000 {
		w, h := 1+r.IntN(80), 1+r.IntN(60)
		a, b := NewSize(w, h, i%2 == 0), NewSize(w, h, i%2 == 0)
		rect, radius := randRect(r, w, h), r.IntN(40)-3
		a.StrokeRounded(rect, radius)
		in := rect.Inset(1)
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			for x := rect.Min.X; x < rect.Max.X; x++ {
				if inRounded(rect, radius, x, y) && !inRounded(in, radius-1, x, y) {
					b.set(x, y, true)
				}
			}
		}
		if !bytes.Equal(a.Pix, b.Pix) {
			t.Fatalf("case %d %v radius %d: stroke differs from the oracle", i, rect, radius)
		}
	}
}

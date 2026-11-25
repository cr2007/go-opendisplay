package main

import (
	"image"
	"image/color"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
)

func bwImage(w, h int) *image.Paletted {
	img := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.White, color.Black})
	for y := range h {
		for x := range w {
			if (x*7+y*3)%5 < 2 {
				img.SetColorIndex(x, y, 1)
			}
		}
	}
	return img
}

func TestCheckExact(t *testing.T) {
	tg := opendisplay.Target{Width: 80, Height: 48}
	if err := checkExact(bwImage(80, 48), tg, 0); err != nil {
		t.Fatal(err)
	}
	if err := checkExact(bwImage(48, 80), tg, 90); err != nil {
		t.Fatalf("a portrait image with -rotate 90: %v", err)
	}
	tg.Rotation = 270
	if err := checkExact(bwImage(48, 80), tg, 0); err != nil {
		t.Fatalf("a portrait image on a rotated display: %v", err)
	}
	tg.Rotation = 0
	if err := checkExact(bwImage(81, 48), tg, 0); err == nil || !strings.Contains(err.Error(), "80x48") {
		t.Fatalf("size: %v", err)
	}
	grey := image.NewRGBA(image.Rect(0, 0, 80, 48))
	for i := range grey.Pix {
		grey.Pix[i] = 0xff
	}
	grey.Set(5, 7, color.RGBA{0x80, 0x80, 0x80, 0xff})
	if err := checkExact(grey, tg, 0); err == nil || !strings.Contains(err.Error(), "(5,7)") {
		t.Fatalf("grey pixel: %v", err)
	}
	grey.Set(5, 7, color.RGBA{0, 0, 0, 0x80})
	if err := checkExact(grey, tg, 0); err == nil {
		t.Fatal("a translucent pixel passed")
	}
}

// With exactOptions, Prepare gives every black source pixel one ink and every
// white one another, for each colour scheme.
func TestExactKeepsPixels(t *testing.T) {
	src := bwImage(80, 48)
	for scheme := range 8 {
		_, idx, err := opendisplay.Prepare(src, opendisplay.Target{Width: 80, Height: 48, ColorScheme: scheme, PanelIC: -1}, exactOptions(0, false))
		if err != nil {
			t.Fatal(err)
		}
		ink := map[uint8]uint8{}
		for i, v := range src.Pix {
			if got, ok := ink[v]; ok && got != idx.Pix[i] {
				t.Fatalf("scheme %d: pixel %d has ink %d, not %d", scheme, i, idx.Pix[i], got)
			}
			ink[v] = idx.Pix[i]
		}
		white, black := idx.Palette[ink[0]], idx.Palette[ink[1]]
		if ink[0] == ink[1] || luma(black) >= luma(white) {
			t.Fatalf("scheme %d: white %v, black %v", scheme, white, black)
		}
	}
}

func luma(c color.Color) uint32 {
	r, g, b, _ := c.RGBA()
	return 299*r + 587*g + 114*b
}

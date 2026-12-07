package main

import (
	"image"
	"image/color"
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
		rgba := func(i uint8) color.RGBA { return color.RGBAModel.Convert(idx.Palette[i]).(color.RGBA) }
		white, black := rgba(ink[0]), rgba(ink[1])
		if ink[0] == ink[1] || luma(black) >= luma(white) {
			t.Fatalf("scheme %d: white %v, black %v", scheme, white, black)
		}
	}
}

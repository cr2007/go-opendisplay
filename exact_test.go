package opendisplay

import (
	"image"
	"image/color"
	"strings"
	"testing"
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
	tg := Target{Width: 80, Height: 48}
	if err := CheckExact(bwImage(80, 48), tg, 0); err != nil {
		t.Fatal(err)
	}
	if err := CheckExact(bwImage(48, 80), tg, 90); err != nil {
		t.Fatalf("a portrait image with -rotate 90: %v", err)
	}
	tg.Rotation = 270
	if err := CheckExact(bwImage(48, 80), tg, 0); err != nil {
		t.Fatalf("a portrait image on a rotated display: %v", err)
	}
	tg.Rotation = 0
	if err := CheckExact(bwImage(81, 48), tg, 0); err == nil || !strings.Contains(err.Error(), "80x48") {
		t.Fatalf("size: %v", err)
	}
	grey := image.NewRGBA(image.Rect(0, 0, 80, 48))
	for i := range grey.Pix {
		grey.Pix[i] = 0xff
	}
	grey.Set(5, 7, color.RGBA{0x80, 0x80, 0x80, 0xff})
	if err := CheckExact(grey, tg, 0); err == nil || !strings.Contains(err.Error(), "(5,7)") {
		t.Fatalf("grey pixel: %v", err)
	}
	grey.Set(5, 7, color.RGBA{0, 0, 0, 0x80})
	if err := CheckExact(grey, tg, 0); err == nil {
		t.Fatal("a translucent pixel passed")
	}
}

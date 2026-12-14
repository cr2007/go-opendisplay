package opendisplay

import (
	"bytes"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/palettes"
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

func TestTargetCanvasSize(t *testing.T) {
	for rot, want := range map[int][2]int{0: {800, 480}, 90: {480, 800}, 180: {800, 480}, 270: {480, 800}} {
		if w, h := (Target{Width: 800, Height: 480, Rotation: rot}).CanvasSize(); w != want[0] || h != want[1] {
			t.Errorf("rotation %d: %dx%d, want %dx%d", rot, w, h, want[0], want[1])
		}
	}
}

func TestPrepareExactMatchesBothPalettes(t *testing.T) {
	targets := []Target{{Width: 80, Height: 48, PanelIC: -1}, {Width: 80, Height: 48, ColorScheme: palettes.BWGBRY, PanelIC: 35},
		{Width: 80, Height: 48, ColorScheme: palettes.BWGBRYSplit, PanelIC: 66}, {Width: 80, Height: 48, ColorScheme: palettes.BWRY, PanelIC: 55}}
	for _, tg := range targets {
		for _, rot := range []int{0, 90} {
			img := bwImage(80, 48)
			if rot == 90 {
				img = bwImage(48, 80)
			}
			got, idx, err := PrepareExact(img, tg, rot)
			if err != nil || idx == nil {
				t.Fatalf("scheme %d, rotate %d: %v", tg.ColorScheme, rot, err)
			}
			for _, ideal := range []bool{false, true} {
				o := PrepareOptions{Rotate: rot, Dither: dither.DefaultOptions(), Ideal: ideal}
				o.Dither.Mode = dither.None
				want, _, err := Prepare(img, tg, o)
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("scheme %d, panel %d, rotate %d, ideal %v: bytes differ (%v)", tg.ColorScheme, tg.PanelIC, rot, ideal, err)
				}
			}
		}
	}
	if _, _, err := PrepareExact(bwImage(81, 48), targets[0], 0); err == nil {
		t.Fatal("a wrong size passed")
	}
}

func TestPrepareExactKeepsTwoInks(t *testing.T) {
	src := bwImage(80, 48)
	luma := func(c color.Color) uint32 { r, g, b, _ := c.RGBA(); return 2126*r + 7152*g + 722*b }
	for scheme := range 8 {
		_, idx, err := PrepareExact(src, Target{Width: 80, Height: 48, ColorScheme: scheme, PanelIC: -1}, 0)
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
		if ink[0] == ink[1] || luma(idx.Palette[ink[1]]) >= luma(idx.Palette[ink[0]]) {
			t.Fatalf("scheme %d: white is ink %d, black is ink %d", scheme, ink[0], ink[1])
		}
	}
}

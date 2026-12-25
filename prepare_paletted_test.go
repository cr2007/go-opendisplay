package opendisplay

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"github.com/cr2007/go-opendisplay/dither"
)

var (
	black = color.RGBA{0, 0, 0, 255}
	white = color.RGBA{255, 255, 255, 255}
)

func checkerPaletted(w, h int, pal color.Palette) *image.Paletted {
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	for i := range img.Pix {
		img.Pix[i] = uint8((i/7 + i/w/5) % 2)
	}
	return img
}

func exactOptions() PrepareOptions {
	o := PrepareOptions{Dither: dither.DefaultOptions(), Ideal: true}
	o.Dither.Mode = dither.None
	return o
}

func TestPreparePalettedMatchesGeneric(t *testing.T) {
	mono := Target{Width: 40, Height: 24, PanelIC: -1}
	bwr := Target{Width: 40, Height: 24, ColorScheme: 1, PanelIC: -1}
	gray := checkerPaletted(40, 24, color.Palette{black, white, color.RGBA{128, 128, 128, 255}})
	gray.Pix[5] = 2
	clear := checkerPaletted(40, 24, color.Palette{black, color.NRGBA{0, 0, 0, 100}})
	big := checkerPaletted(50, 30, color.Palette{black, white})
	burkes := exactOptions()
	burkes.Dither.Mode = dither.Burkes
	noSnap := exactOptions()
	noSnap.Dither.Snap = false
	cases := []struct {
		name string
		img  image.Image
		t    Target
		o    PrepareOptions
	}{
		{"mono inks", checkerPaletted(40, 24, color.Palette{black, white}), mono, exactOptions()},
		{"bwr inks", checkerPaletted(40, 24, color.Palette{color.RGBA{255, 0, 0, 255}, white}), bwr, exactOptions()},
		{"one grey pixel", gray, mono, burkes},
		{"translucent entry", clear, mono, exactOptions()},
		{"sub image", big.SubImage(image.Rect(3, 2, 43, 26)), mono, exactOptions()},
		{"rotated", checkerPaletted(24, 40, color.Palette{black, white}), Target{Width: 40, Height: 24, Rotation: 90, PanelIC: -1}, exactOptions()},
		{"fit", big, mono, exactOptions()},
		{"no snap", checkerPaletted(40, 24, color.Palette{black, white}), mono, noSnap},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, idx, err := Prepare(c.img, c.t, c.o)
			if err != nil {
				t.Fatal(err)
			}
			wantData, wantIdx, err := Prepare(struct{ image.Image }{c.img}, c.t, c.o)
			if err != nil {
				t.Fatal(err)
			}
			differs := !bytes.Equal(data, wantData) || !bytes.Equal(idx.Pix, wantIdx.Pix) || idx.Rect != wantIdx.Rect
			if differs {
				t.Fatal("paletted input differs from the generic path")
			}
		})
	}
}

func TestPreparePalettedAllocs(t *testing.T) {
	img := checkerPaletted(800, 480, color.Palette{black, white})
	tg := Target{Width: 800, Height: 480, PanelIC: -1}
	o := exactOptions()
	if n := testing.AllocsPerRun(5, func() {
		if _, _, err := Prepare(img, tg, o); err != nil {
			t.Fatal(err)
		}
	}); n > 50 {
		t.Fatalf("Prepare of an exact paletted frame made %v allocations, want at most 50", n)
	}
}

package dither

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

// FuzzLoadPalette dithers a picture with each accepted palette file. A pixel with the nominal colour
// of the last ink gets an ink of that colour in each mode.
func FuzzLoadPalette(f *testing.F) {
	names, err := filepath.Glob("testdata/palettes/*.json")
	if err != nil || len(names) == 0 {
		f.Fatalf("no seed files: %v", err)
	}
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	img := image.NewRGBA(image.Rect(0, 0, 5, 4))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 37)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := LoadPalette(data)
		if err != nil {
			return
		}
		n := len(p.Preview())
		badSize := n != p.Len() || n < 2 || n > 256
		if badSize {
			t.Fatalf("palette of %d entries, preview of %d", p.Len(), n)
		}
		ink := p.entries[n-1].nominal
		img.Set(1, 1, color.RGBA{ink[0], ink[1], ink[2], 0xff})
		o := DefaultOptions()
		o.DBS = &DBSParams{ViewingDistanceCM: 40, PPI: 127, MaxPasses: 2}
		for m := range modeNames {
			o.Mode = Mode(m)
			out, err := Dither(img, p, o)
			if err != nil {
				t.Fatalf("mode %v: %v", o.Mode, err)
			}
			if got := p.entries[out.ColorIndexAt(1, 1)]; p.entries[n-1].name != "" && got.nominal != ink {
				t.Fatalf("mode %v: a pixel of colour %v gets %+v", o.Mode, ink, got)
			}
		}
	})
}

package dither

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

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
	img.Set(1, 1, color.RGBA{0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := LoadPalette(data)
		if err != nil {
			return
		}
		if n := len(p.Preview()); n != p.Len() || n < 2 || n > 256 {
			t.Fatalf("palette of %d entries, preview of %d", p.Len(), n)
		}
		// A palette file can hold any finite colour. Every mode must still finish.
		o := DefaultOptions()
		o.DBS = &DBSParams{ViewingDistanceCM: 40, PPI: 127, MaxPasses: 2}
		for m := range modeNames {
			o.Mode = Mode(m)
			if _, err := Dither(img, p, o); err != nil {
				t.Fatalf("mode %v: %v", o.Mode, err)
			}
		}
	})
}

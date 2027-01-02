package dither

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// paletteFile gives an ink for each 6 bytes of data, L*a*b* and then the nominal colour, and the
// palette file of these inks.
func paletteFile(data []byte) (entries []paletteEntry, file []byte) {
	file = []byte(`{"format": "epaper-palette", "version": 1, "entries": [`)
	for i := 0; i+6 <= len(data); i += 6 {
		c, name := data[i:], fmt.Sprint("ink ", i/6)
		e := paletteEntry{appearance: lab{float64(c[0] % 101), float64(int8(c[1])), float64(int8(c[2]))}, name: name, nominal: [3]uint8(c[3:])}
		entries = append(entries, e)
		file = fmt.Appendf(file, `{"appearance": [%v, %v, %v], "name": %q, "nominal": "#%x"},`, e.appearance.l, e.appearance.a, e.appearance.b, name, c[3:6])
	}
	return entries, append(bytes.TrimSuffix(file, []byte(",")), "]}"...)
}

// FuzzLoadPalette dithers a picture with each accepted palette file: data, or a file of inks from
// data, which LoadPalette gives back. A pixel with the nominal colour of the last ink gets an ink of
// that colour in each mode.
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
		f.Add(b, false)
	}
	f.Add([]byte("\x00\x00\x00\x00\x00\x00\x64\x00\x00\xff\xff\xff\x32\x40\x30\xff\x10\x20"), true)
	img := image.NewRGBA(image.Rect(0, 0, 5, 4))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 37)
	}
	f.Fuzz(func(t *testing.T, data []byte, made bool) {
		var inks []paletteEntry
		if made {
			inks, data = paletteFile(data)
		}
		p, err := LoadPalette(data)
		if err != nil {
			return
		}
		if made && !slices.Equal(p.entries, inks) {
			t.Fatalf("the file\n%s\ngives %+v", data, p.entries)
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

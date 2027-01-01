package dither

import (
	"bytes"
	"encoding/json"
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

type goldenOptions struct {
	Mode       string  `json:"mode"`
	Serpentine bool    `json:"serpentine"`
	Exposure   float64 `json:"exposure"`
	Saturation float64 `json:"saturation"`
	Shadows    float64 `json:"shadows"`
	Highlights float64 `json:"highlights"`
	Tone       float64 `json:"tone"`
	Gamut      float64 `json:"gamut"`
	Anchor     bool    `json:"anchor"`
	Snap       bool    `json:"snap"`
	DBS        *struct {
		MaxPasses         int      `json:"max_passes"`
		ViewingDistanceCM *float64 `json:"viewing_distance_cm"`
		PPI               *float64 `json:"ppi"`
	} `json:"dbs"`
}

type goldenFile struct {
	Images map[string]struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"images"`
	Palettes map[string]struct {
		PreviewRGB [][3]uint8     `json:"preview_rgb"`
		Inks       map[string]int `json:"inks"`
	} `json:"palettes"`
	Cases []struct {
		ID       string        `json:"id"`
		Category string        `json:"category"`
		Image    string        `json:"image"`
		Palette  string        `json:"palette"`
		Options  goldenOptions `json:"options"`
		Offset   int           `json:"offset"`
		Length   int           `json:"length"`
	} `json:"cases"`
}

func readGolden(t *testing.T) (goldenFile, []byte) {
	t.Helper()
	var g goldenFile
	data, err := os.ReadFile(filepath.Join("testdata", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatal(err)
	}
	blob, err := os.ReadFile(filepath.Join("testdata", "golden.bin"))
	if err != nil {
		t.Fatal(err)
	}
	return g, blob
}

func loadTestPalette(t *testing.T, name string) Palette {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "palettes", name))
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadPalette(data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return p
}

func TestPalettePreviewAndInks(t *testing.T) {
	g, _ := readGolden(t)
	for name, want := range g.Palettes {
		p := loadTestPalette(t, name)
		prev := p.Preview()
		if len(prev) != len(want.PreviewRGB) {
			t.Fatalf("%s: %d entries, want %d", name, len(prev), len(want.PreviewRGB))
		}
		for i, c := range want.PreviewRGB {
			if p.srgb[i] != c {
				t.Errorf("%s entry %d: preview %v, want %v", name, i, p.srgb[i], c)
			}
		}
		for ink, i := range want.Inks {
			if got, ok := p.IndexOf(ink); !ok || got != i {
				t.Errorf("%s: IndexOf(%q) = %d, %v; want %d", name, ink, got, ok, i)
			}
		}
	}
}

func TestGolden(t *testing.T) {
	g, blob := readGolden(t)
	images := map[string]*image.RGBA{}
	for name, info := range g.Images {
		raw, err := os.ReadFile(filepath.Join("testdata", "images", name+".rgb"))
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, info.Width, info.Height))
		for i := range info.Width * info.Height {
			copy(img.Pix[4*i:], raw[3*i:3*i+3])
			img.Pix[4*i+3] = 0xff
		}
		images[name] = img
	}
	palettes := map[string]Palette{}
	for name := range g.Palettes {
		palettes[name] = loadTestPalette(t, name)
	}
	pass, total := map[string]int{}, map[string]int{}
	for _, c := range g.Cases {
		total[c.Category]++
		mode, err := ParseMode(c.Options.Mode)
		if err != nil {
			t.Fatalf("%s: %v", c.ID, err)
		}
		o := Options{
			Mode: mode, Serpentine: c.Options.Serpentine, Exposure: c.Options.Exposure,
			Saturation: c.Options.Saturation, Shadows: c.Options.Shadows, Highlights: c.Options.Highlights,
			Tone: c.Options.Tone, Gamut: c.Options.Gamut, Anchor: c.Options.Anchor, Snap: c.Options.Snap,
		}
		if d := c.Options.DBS; d != nil {
			p := DefaultDBSParams()
			p.MaxPasses = d.MaxPasses
			if d.ViewingDistanceCM != nil {
				p.ViewingDistanceCM = *d.ViewingDistanceCM
			}
			if d.PPI != nil {
				p.PPI = *d.PPI
			}
			o.DBS = &p
		}
		out, err := Dither(images[c.Image], palettes[c.Palette], o)
		if err != nil {
			t.Errorf("%s: %v", c.ID, err)
			continue
		}
		want := blob[c.Offset : c.Offset+c.Length]
		if bytes.Equal(out.Pix, want) {
			pass[c.Category]++
			continue
		}
		diff, first := 0, -1
		for i := range want {
			if out.Pix[i] != want[i] {
				diff++
				if first < 0 {
					first = i
				}
			}
		}
		t.Errorf("%s: %d of %d pixels differ, first at %d", c.ID, diff, len(want), first)
	}
	for cat, n := range total {
		t.Logf("%s: %d of %d cases match", cat, pass[cat], n)
	}
}

func TestDefaults(t *testing.T) {
	o := DefaultOptions()
	isDefault := !needsPreprocess(o) && o.Mode == Burkes && o.Serpentine && o.Anchor && o.Snap && o.DBS == nil
	if !isDefault {
		t.Errorf("DefaultOptions() = %+v", o)
	}
	for i, n := range modeNames {
		m, err := ParseMode(n)
		roundTrips := err == nil && m == Mode(i) && m.String() == n
		if !roundTrips {
			t.Errorf("ParseMode(%q) = %v, %v", n, m, err)
		}
	}
	if _, err := ParseMode("bayer"); err == nil {
		t.Error("ParseMode accepted an unknown name")
	}
}

func TestLoadPaletteErrors(t *testing.T) {
	for _, doc := range []string{
		`{"format":"x","version":1,"entries":[]}`,
		`{"format":"epaper-palette","version":2,"entries":[]}`,
		`{"format":"epaper-palette","version":1.0,"entries":[]}`,
		`{"format":"epaper-palette","version":1,"entries":[{"appearance":[50,0,0]}]}`,
		`{"format":"epaper-palette","version":1,"entries":[{"appearance":[50,0,0],"name":"a"},{"appearance":[0,0,0]}]}`,
		`{"format":"epaper-palette","version":1,"entries":[{"appearance":[50,0,0],"name":"a","nominal":"#+f+f+f"},{"appearance":[0,0,0]}]}`,
		`{"format":"epaper-palette","version":1,"entries":[{"appearance":[90,0,0],"name":"white","nominal":"#ffffff"},{"appearance":[0,0,0]}]}`,
		`{"format":"epaper-palette","version":1,"entries":[{"appearance":[0,0,0],"name":"a","nominal":"#000000"},{"appearance":[9,0,0],"name":"a","nominal":"#010101"}]}`,
		`{"format":"epaper-palette","version":1,"entries":[{"appearance":[0,0,0],"name":"a","nominal":"#000000"},{"appearance":[9,0,0],"name":"b","nominal":"#000000"}]}`,
		`{"format":"epaper-palette","version":1,"entries":[{"appearance":[0,0,0],"name":"","nominal":"#000000"},{"appearance":[90,0,0]}]}`,
	} {
		if _, err := LoadPalette([]byte(doc)); err == nil {
			t.Errorf("LoadPalette accepted %s", doc)
		}
	}
}

func TestAlphaOnWhite(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	copy(img.Pix, []byte{10, 20, 30, 255, 0, 0, 0, 0, 100, 0, 200, 128})
	got := make([]byte, 9)
	toRGB(got, img, 0)
	want := []byte{10, 20, 30, 255, 255, 255, 177, 127, 227}
	if !bytes.Equal(got, want) {
		t.Errorf("toRGB = %v, want %v", got, want)
	}
}

func TestDitherRejectsBadOptions(t *testing.T) {
	p := loadTestPalette(t, "ideal_bwr.json")
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for _, o := range []Options{
		{Tone: 1.5, Exposure: 1, Saturation: 1},
		{Gamut: -0.1, Exposure: 1, Saturation: 1},
		{Mode: Mode(42), Exposure: 1, Saturation: 1},
		{DBS: &DBSParams{PPI: 0, ViewingDistanceCM: 40}, Exposure: 1, Saturation: 1},
		{DBS: &DBSParams{PPI: 127, ViewingDistanceCM: math.Inf(1)}, Exposure: 1, Saturation: 1},
		{DBS: &DBSParams{PPI: 127, ViewingDistanceCM: 40, MaxPasses: -1}, Exposure: 1, Saturation: 1},
		{DBS: &DBSParams{PPI: 1e5, ViewingDistanceCM: 40}, Exposure: 1, Saturation: 1},
		{Tone: math.NaN(), Exposure: 1, Saturation: 1},
		{},
		{Exposure: math.NaN(), Saturation: 1},
		{Exposure: -1, Saturation: 1},
	} {
		if _, err := Dither(img, p, o); err == nil {
			t.Errorf("Dither accepted %+v", o)
		}
	}
	if _, err := Dither(img, Palette{}, DefaultOptions()); err == nil {
		t.Error("Dither accepted an empty palette")
	}
	out, err := Dither(image.NewRGBA(image.Rect(5, 5, 7, 6)), p, DefaultOptions())
	movedToOrigin := err == nil && out.Bounds() == image.Rect(0, 0, 2, 1) && len(out.Palette) == p.Len()
	if !movedToOrigin {
		t.Errorf("Dither on an offset image: %v, %v", out.Bounds(), err)
	}
}

// TestDitherPanicsOnTheCaller gives Dither images that are not whole. The caller must be
// able to recover, so the panic must not be in another goroutine.
func TestDitherPanicsOnTheCaller(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	r := image.Rect(0, 0, 400, 300)
	pix := make([]byte, 4*400*300-1)
	for _, img := range []image.Image{&image.RGBA{Pix: pix, Stride: 1600, Rect: r}, &image.NRGBA{Pix: pix, Stride: 1600, Rect: r}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%T that is not whole gave no panic", img)
				}
			}()
			_, _ = Dither(img, loadTestPalette(t, "ideal_bwr.json"), DefaultOptions())
		}()
	}
}

func TestLoadPaletteRefusesBadAppearance(t *testing.T) {
	doc := func(a string) []byte {
		return []byte(`{"format":"epaper-palette","version":1,"entries":[{"appearance":[0,0,0]},{"appearance":` + a + `}]}`)
	}
	if _, err := LoadPalette(doc("[90,0,0]")); err != nil {
		t.Fatalf("base document: %v", err)
	}
	for _, a := range []string{"[0,0]", "[]", "[0,0,0,9]", "[null,0,0]"} {
		if _, err := LoadPalette(doc(a)); err == nil {
			t.Errorf("appearance %s was accepted", a)
		}
	}
}

func TestShadowsAndHighlightsClampToTheirRange(t *testing.T) {
	run := func(shadows, highlights float64) [][3]float64 {
		px := [][3]float64{{0.02, 0.02, 0.02}, {0.7, 0.7, 0.7}}
		applyShadowsHighlights(px, shadows, highlights)
		return px
	}
	for _, c := range []struct{ shadows, highlights, asShadows, asHighlights float64 }{
		{3, 0.5, 1, 0.5}, {0.5, 3, 0.5, 1}, {-1, 0.5, 0, 0.5}, {0.5, -1, 0.5, 0},
	} {
		if got, want := run(c.shadows, c.highlights), run(c.asShadows, c.asHighlights); !slices.Equal(got, want) {
			t.Errorf("shadows %v, highlights %v: %v, want %v", c.shadows, c.highlights, got, want)
		}
	}
}

func TestDBSDefaultsAndPassLimit(t *testing.T) {
	if d := DefaultDBSParams(); d != (DBSParams{ViewingDistanceCM: 40, PPI: 127, MaxPasses: 10}) {
		t.Fatalf("defaults %+v, want 40 cm, 127 ppi, 10 passes", d)
	}
	img := image.NewGray(image.Rect(0, 0, 32, 32))
	for i := range img.Pix {
		img.Pix[i] = uint8(i / 4)
	}
	run := func(dbs *DBSParams) []uint8 {
		o := DefaultOptions()
		o.DBS = dbs
		out, err := Dither(img, loadTestPalette(t, "ideal_mono.json"), o)
		if err != nil {
			t.Fatal(err)
		}
		return out.Pix
	}
	d := DefaultDBSParams()
	d.MaxPasses = 0
	if !slices.Equal(run(&d), run(nil)) {
		t.Error("0 passes changed the image")
	}
}

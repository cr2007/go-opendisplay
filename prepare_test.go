package opendisplay

import (
	"bytes"
	"image"
	"image/color"
	"math/bits"
	"os"
	"strings"
	"testing"

	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/palettes"
)

var schemeByName = map[string]int{
	"MONO": 0, "BWR": 1, "BWY": 2, "BWRY": 3, "BWGBRY": 4,
	"GRAYSCALE_4": 5, "GRAYSCALE_16": 6, "SEVEN_COLOR": 7, "BWGBRY_SPLIT": 8,
}

var fitByName = map[string]imaging.FitMode{
	"contain": imaging.FitContain, "cover": imaging.FitCover, "stretch": imaging.FitStretch, "crop": imaging.FitCrop,
}

func loadSource(t *testing.T, w, h int, mode, path string) image.Image {
	t.Helper()
	raw, err := os.ReadFile("testdata/prepare/" + path)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		if mode == "RGB" {
			copy(img.Pix[i*4:], raw[i*3:i*3+3])
			img.Pix[i*4+3] = 255
		} else {
			copy(img.Pix[i*4:], raw[i*4:i*4+4])
		}
	}
	return img
}

func TestPrepareGolden(t *testing.T) {
	g := readJSON[struct {
		Inputs map[string]struct {
			Width, Height int
			Mode, Raw     string
		}
		Cases []struct {
			Name, Input  string
			Capabilities struct {
				Width, Height, Rotation int
				ColorScheme             string  `json:"color_scheme"`
				BWRYCodes               *[4]int `json:"bwry_codes"`
			}
			PanelICType *int `json:"panel_ic_type"`
			Params      struct {
				Fit         string
				DitherMode  string `json:"dither_mode"`
				Rotate      int
				Tone, Gamut float64
				UseMeasured bool `json:"use_measured_palettes"`
			}
			ImageData struct{ File string } `json:"image_data"`
			Index     struct{ File string }
		}
	}](t, "testdata/prepare/cases.json")
	for _, c := range g.Cases {
		t.Run(c.Name, func(t *testing.T) {
			in := g.Inputs[c.Input]
			src := loadSource(t, in.Width, in.Height, in.Mode, in.Raw)
			mode, err := dither.ParseMode(c.Params.DitherMode)
			if err != nil {
				t.Fatal(err)
			}
			opts := dither.DefaultOptions()
			opts.Mode, opts.Tone, opts.Gamut = mode, c.Params.Tone, c.Params.Gamut
			target := Target{
				Width: c.Capabilities.Width, Height: c.Capabilities.Height,
				ColorScheme: schemeByName[c.Capabilities.ColorScheme], Rotation: c.Capabilities.Rotation,
				PanelIC: -1, BWRYCodes: c.Capabilities.BWRYCodes,
			}
			if c.PanelICType != nil {
				target.PanelIC = *c.PanelICType
			}
			data, idx, err := Prepare(src, target, PrepareOptions{
				Fit: fitByName[c.Params.Fit], Rotate: c.Params.Rotate, Dither: opts, Ideal: !c.Params.UseMeasured,
			})
			if err != nil {
				t.Fatal(err)
			}
			wantIdx, _ := os.ReadFile("testdata/prepare/" + c.Index.File)
			if !bytes.Equal(idx.Pix, wantIdx) {
				t.Errorf("palette indexes differ")
			}
			wantData, _ := os.ReadFile("testdata/prepare/" + c.ImageData.File)
			if !bytes.Equal(data, wantData) {
				t.Errorf("image data differs (%d vs %d bytes)", len(data), len(wantData))
			}
		})
	}
}

func TestPrepareRejectsBadPanel(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	half := 1 << (bits.UintSize / 2)
	quarter := 1 << (bits.UintSize - 2)
	for _, tg := range []Target{{Width: half, Height: half}, {Width: quarter, Height: 4}, {Width: 65535, Height: 65535}, {Width: 0, Height: 0}, {Width: 800, Height: 0}, {Width: 0, Height: 480}} {
		if _, _, err := Prepare(src, tg, PrepareOptions{Dither: dither.DefaultOptions()}); err == nil {
			t.Errorf("%dx%d panel accepted", tg.Width, tg.Height)
		}
	}
}

func TestPreviewGolden(t *testing.T) {
	g := readJSON[struct {
		Cases []struct {
			Name, Input     string
			Width, Height   int
			ColorScheme     string `json:"color_scheme"`
			DisplayRotation int    `json:"display_rotation"`
			Rotate          int
			Preview         struct {
				File          string
				Width, Height int
			}
		}
	}](t, "testdata/preview/cases.json")
	hdr := readJSON[struct {
		Width, Height int
		Mode          string
	}](t, "testdata/prepare/inputs/text.json")
	src := loadSource(t, hdr.Width, hdr.Height, hdr.Mode, "inputs/text.raw")
	for _, c := range g.Cases {
		t.Run(c.Name, func(t *testing.T) {
			target := Target{Width: c.Width, Height: c.Height, ColorScheme: schemeByName[c.ColorScheme], Rotation: c.DisplayRotation, PanelIC: -1}
			_, idx, err := Prepare(src, target, PrepareOptions{Fit: imaging.FitContain, Rotate: c.Rotate, Dither: dither.DefaultOptions()})
			if err != nil {
				t.Fatal(err)
			}
			got, err := Preview(idx, target, c.Rotate)
			if err != nil {
				t.Fatal(err)
			}
			if got.Bounds().Dx() != c.Preview.Width || got.Bounds().Dy() != c.Preview.Height {
				t.Fatalf("size %v, want %dx%d", got.Bounds().Size(), c.Preview.Width, c.Preview.Height)
			}
			want, _ := os.ReadFile("testdata/preview/" + c.Preview.File)
			rgb := make([]byte, 0, len(want))
			for i := 0; i < len(got.Pix); i += 4 {
				rgb = append(rgb, got.Pix[i:i+3]...)
			}
			if !bytes.Equal(rgb, want) {
				t.Errorf("preview pixels differ")
			}
		})
	}
}

func TestPrepareNegativeRotate(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	tg := Target{Width: 3, Height: 2, ColorScheme: 0, PanelIC: -1}
	_, neg, err := Prepare(src, tg, PrepareOptions{Rotate: -90, Dither: dither.DefaultOptions()})
	if err != nil {
		t.Fatalf("-90: %v", err)
	}
	_, pos, err := Prepare(src, tg, PrepareOptions{Rotate: 270, Dither: dither.DefaultOptions()})
	if err != nil || !bytes.Equal(neg.Pix, pos.Pix) {
		t.Fatalf("-90 and 270 differ: %v", err)
	}
}

func TestFittedKeepsAPanelSizePalettedImage(t *testing.T) {
	opaque := checkerPaletted(8, 4, color.Palette{color.White, color.Black})
	clearInk := checkerPaletted(8, 4, color.Palette{color.White, color.Transparent})
	for _, c := range []struct {
		img    *image.Paletted
		rotate int
		same   bool
	}{{opaque, 0, true}, {opaque, 360, true}, {opaque, 180, false}, {clearInk, 0, false}} {
		got, err := fitted(c.img, Target{Width: 8, Height: 4}, PrepareOptions{Rotate: c.rotate})
		if err != nil || (got == image.Image(c.img)) != c.same {
			t.Errorf("rotate %d, opaque %v: same image %v, %v; want %v", c.rotate, c.img.Opaque(), got == image.Image(c.img), err, c.same)
		}
	}
}

func TestPrepareTakesPanelICMinusOneAsUnknown(t *testing.T) {
	img := checkerPaletted(8, 4, color.Palette{color.White, color.Gray{128}})
	for _, scheme := range []int{palettes.BWRY, 5} {
		var got [2][]byte
		for i, ic := range []int{-1, 0xFFFF} {
			data, _, err := Prepare(img, Target{Width: 8, Height: 4, ColorScheme: scheme, PanelIC: ic}, PrepareOptions{Dither: dither.DefaultOptions()})
			if err != nil {
				t.Fatalf("scheme %d, panel IC %d: %v", scheme, ic, err)
			}
			got[i] = data
		}
		if !bytes.Equal(got[0], got[1]) {
			t.Errorf("scheme %d: panel IC -1 differs from a panel IC with no table", scheme)
		}
	}
}

func TestPrepareChecksTheCodeMap(t *testing.T) {
	img := checkerPaletted(8, 4, color.Palette{color.White, color.Black})
	for _, c := range []struct {
		codes [4]int
		ok    bool
	}{{[4]int{3, 2, 1, 0}, true}, {[4]int{0, 1, 2, 2}, false}, {[4]int{0, 1, 2, 4}, false}, {[4]int{-1, 1, 2, 3}, false}, {[4]int{0, 1, 2, 67}, false}} {
		_, _, err := Prepare(img, Target{Width: 8, Height: 4, ColorScheme: palettes.BWRY, BWRYCodes: &c.codes}, PrepareOptions{Dither: dither.DefaultOptions()})
		if (err == nil) != c.ok {
			t.Errorf("code map %v: error %v, want ok %v", c.codes, err, c.ok)
		}
	}
}

func TestPreparePixelLimitEdge(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	for _, c := range []struct {
		tg      Target
		limited bool
	}{
		{Target{Width: MaxPanelPixels, Height: 1}, false},
		{Target{Width: 1, Height: MaxPanelPixels}, false},
		{Target{Width: 4096, Height: 4096}, false},
		{Target{Width: 4097, Height: 4096}, true},
	} {
		c.tg.Rotation = 45
		_, _, err := Prepare(src, c.tg, PrepareOptions{})
		if err == nil || strings.Contains(err.Error(), "pixel limit") != c.limited {
			t.Errorf("%dx%d panel turned by 45 degrees: %v; want the pixel limit error: %v, else the rotation error", c.tg.Width, c.tg.Height, err, c.limited)
		}
	}
}

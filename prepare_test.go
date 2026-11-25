package opendisplay

import (
	"bytes"
	"encoding/json"
	"image"
	"os"
	"testing"

	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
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

// Golden cases from py-opendisplay prepare_image (tools/oracle/gen_prepare.py).
func TestPrepareGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/prepare/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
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
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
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

func TestPrepareRejectsHugePanel(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	if _, _, err := Prepare(src, Target{Width: 65535, Height: 65535}, PrepareOptions{}); err == nil {
		t.Fatal("65535x65535 panel accepted")
	}
}

// A config with no panel size must not give an empty frame.
func TestPrepareRejectsEmptyPanel(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	for _, tg := range []Target{{Width: 0, Height: 0}, {Width: 800, Height: 0}, {Width: 0, Height: 480}} {
		if _, _, err := Prepare(src, tg, PrepareOptions{}); err == nil {
			t.Errorf("%dx%d panel accepted", tg.Width, tg.Height)
		}
	}
}

// Golden cases from py-opendisplay preview_image (tools/oracle/gen_preview.py).
func TestPreviewGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/preview/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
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
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	var hdr struct {
		Width, Height int
		Mode          string
	}
	h, _ := os.ReadFile("testdata/prepare/inputs/text.json")
	if err := json.Unmarshal(h, &hdr); err != nil {
		t.Fatal(err)
	}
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

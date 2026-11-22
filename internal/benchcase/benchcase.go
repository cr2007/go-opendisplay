// Package benchcase holds the Prepare benchmark cases. The Python benchmark
// uses the same case names, so do not rename them.
package benchcase

import (
	"image"
	_ "image/png"
	"os"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
)

// Photo is the benchmark source image, relative to the repo root.
const Photo = "testdata/bench/photo.png"

// Case is one Prepare configuration.
type Case struct {
	Name          string
	Width, Height int
	Scheme, Panel int // firmware color_scheme and panel_ic_type (-1 = unknown)
	Mode          dither.Mode
	Tone, Gamut   float64
	DBS           bool
}

// Cases are the 12 shared cases. All use fit cover, rotate 0 and measured palettes.
var Cases = []Case{
	{"mono_800x480_burkes", 800, 480, 0, 0x3B, dither.Burkes, 0, 0, false},
	{"mono_800x480_floyd_steinberg", 800, 480, 0, 0x3B, dither.FloydSteinberg, 0, 0, false},
	{"mono_800x480_atkinson", 800, 480, 0, 0x3B, dither.Atkinson, 0, 0, false},
	{"mono_800x480_ordered", 800, 480, 0, 0x3B, dither.Ordered, 0, 0, false},
	{"mono_800x480_none", 800, 480, 0, 0x3B, dither.None, 0, 0, false},
	{"bwr_400x300_burkes", 400, 300, 1, -1, dither.Burkes, 0, 0, false},
	{"bwry_400x300_burkes", 400, 300, 3, -1, dither.Burkes, 0, 0, false},
	{"gray4_800x480_burkes", 800, 480, 5, 0x0008, dither.Burkes, 0, 0, false},
	{"bwgbry_800x480_burkes", 800, 480, 4, -1, dither.Burkes, 0, 0, false},
	{"bwgbry_800x480_fs_tone_gamut", 800, 480, 4, -1, dither.FloydSteinberg, 1, 1, false},
	{"seven_color_600x448_burkes", 600, 448, 7, -1, dither.Burkes, 0, 0, false},
	{"mono_400x300_dbs", 400, 300, 0, 0x3B, dither.Burkes, 0, 0, true},
}

// Target returns the panel for the case.
func (c Case) Target() opendisplay.Target {
	return opendisplay.Target{Width: c.Width, Height: c.Height, ColorScheme: c.Scheme, PanelIC: c.Panel}
}

// Options returns dither.DefaultOptions with the case changes, fit cover.
func (c Case) Options() opendisplay.PrepareOptions {
	o := dither.DefaultOptions()
	o.Mode, o.Tone, o.Gamut = c.Mode, c.Tone, c.Gamut
	if c.DBS {
		p := dither.DefaultDBSParams()
		o.DBS = &p
	}
	return opendisplay.PrepareOptions{Fit: imaging.FitCover, Dither: o}
}

// Load decodes an image file.
func Load(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

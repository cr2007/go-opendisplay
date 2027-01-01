package opendisplay

import (
	"fmt"
	"image"
	"image/draw"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/onepass"
	"github.com/cr2007/go-opendisplay/palettes"
)

// Target describes the panel an image is prepared for.
type Target struct {
	Width, Height int
	ColorScheme   int     // firmware color_scheme value
	Rotation      int     // display rotation in degrees (0, 90, 180, 270)
	PanelIC       int     // panel_ic_type, or -1 when unknown
	BWRYCodes     *[4]int // the config's BWRY code_map, or nil
}

// TargetFor builds the Target of a display from its config capabilities.
func TargetFor(caps config.Capabilities) Target {
	t := Target{Width: int(caps.Width), Height: int(caps.Height), ColorScheme: int(caps.ColorScheme),
		Rotation: caps.Rotation, PanelIC: int(caps.PanelICType)}
	if c := caps.BWRYCodes; c != nil {
		t.BWRYCodes = &[4]int{int(c[0]), int(c[1]), int(c[2]), int(c[3])}
	}
	return t
}

// MaxPanelPixels caps the panel size from the device config, so a bad config
// cannot make Prepare allocate gigabytes.
const MaxPanelPixels = 16 << 20

// PrepareOptions controls fitting and dithering.
type PrepareOptions struct {
	Fit    imaging.FitMode
	Rotate int // extra clockwise source rotation in degrees
	Dither dither.Options
	Ideal  bool // use idealised palettes instead of measured ones
}

// Prepare makes an image opaque, rotates it by the display rotation plus
// o.Rotate, fits it to the panel, dithers it and encodes the frame. It returns
// the uncompressed frame and the dithered palette indexes. It does not convert
// colour profiles; package icc does that.
func Prepare(img image.Image, t Target, o PrepareOptions) ([]byte, *image.Paletted, error) {
	tooLarge := t.Width > MaxPanelPixels || t.Height > MaxPanelPixels ||
		int64(t.Width)*int64(t.Height) > MaxPanelPixels
	if tooLarge {
		return nil, nil, fmt.Errorf("panel %dx%d is above the %d pixel limit", t.Width, t.Height, MaxPanelPixels)
	}
	src, err := fitted(img, t, o)
	if err != nil {
		return nil, nil, err
	}
	pal, err := palettes.ForDisplay(t.PanelIC, t.ColorScheme, !o.Ideal)
	if err != nil {
		return nil, nil, err
	}
	idx, err := dither.Dither(src, pal, o.Dither)
	if err != nil {
		return nil, nil, err
	}
	bwry := palettes.BWRYCodes(t.PanelIC)
	if t.BWRYCodes != nil {
		seen := 0
		for _, c := range t.BWRYCodes {
			if uint(c) < 4 {
				seen |= 1 << c
			}
		}
		if seen != 0b1111 {
			return nil, nil, fmt.Errorf("device code_map %v is not a permutation of 0..3", *t.BWRYCodes)
		}
		bwry = *t.BWRYCodes
	}
	gray := palettes.Gray4Codes(t.PanelIC)
	data, err := imaging.EncodeFrame(idx, imaging.ColorScheme(t.ColorScheme), u8x4(bwry), *u8x4(gray))
	return data, idx, err
}

// fitted returns img opaque, rotated and fitted to the panel. An opaque
// paletted image at the panel size with no rotation comes back as it is.
func fitted(img image.Image, t Target, o PrepareOptions) (image.Image, error) {
	rot := ((t.Rotation+o.Rotate)%360 + 360) % 360
	p, ok := img.(*image.Paletted)
	asIs := ok && rot == 0 && p.Rect.Dx() == t.Width && p.Rect.Dy() == t.Height && p.Opaque()
	if asIs {
		return p, nil
	}
	sizeFits := func(b image.Rectangle) bool { return b.Dx() == t.Width && b.Dy() == t.Height }
	if rot == 0 && !sizeFits(img.Bounds()) {
		return onepass.Fit(img, t.Width, t.Height, int(o.Fit))
	}
	rgba, err := imaging.Rotate(imaging.Normalize(img), imaging.Rotation(rot))
	if err != nil || sizeFits(rgba.Rect) {
		return rgba, err
	}
	return imaging.Fit(rgba, t.Width, t.Height, o.Fit)
}

func u8x4(v [4]int) *[4]uint8 { return &[4]uint8{uint8(v[0]), uint8(v[1]), uint8(v[2]), uint8(v[3])} }

// Preview renders the dithered indexes from Prepare in the palette colors and
// rotates them back to the source orientation. rotate is the extra source
// rotation given to Prepare.
func Preview(idx *image.Paletted, t Target, rotate int) (*image.RGBA, error) {
	rgba := image.NewRGBA(idx.Bounds())
	draw.Draw(rgba, rgba.Bounds(), idx, idx.Bounds().Min, draw.Src)
	return imaging.Rotate(rgba, imaging.Rotation((360-(t.Rotation+rotate)%360)%360))
}

// CanvasSize gives the size of the image to draw for t: Width x Height, or
// Height x Width when the display is turned by 90 or 270 degrees.
func (t Target) CanvasSize() (w, h int) {
	if t.Rotation%180 != 0 {
		return t.Height, t.Width
	}
	return t.Width, t.Height
}

// PrepareExact checks img with [CheckExact] and encodes it pixel for pixel,
// with no dither: the frame and index image of [Prepare] for a pure black and
// white image at the canvas size, turned by rotate degrees.
func PrepareExact(img image.Image, t Target, rotate int) ([]byte, *image.Paletted, error) {
	if err := CheckExact(img, t, rotate); err != nil {
		return nil, nil, err
	}
	o := PrepareOptions{Rotate: rotate, Dither: dither.DefaultOptions(), Ideal: true}
	o.Dither.Mode = dither.None
	return Prepare(img, t, o)
}

// CheckExact reports whether img can go to the panel of t pixel for pixel:
// it must be pure black and white, at the panel size after the rotation of
// t plus rotate degrees.
func CheckExact(img image.Image, t Target, rotate int) error {
	t.Rotation += rotate
	w, h := t.CanvasSize()
	b := img.Bounds()
	if b.Dx() != w || b.Dy() != h {
		return fmt.Errorf("image is %dx%d, the panel needs %dx%d", b.Dx(), b.Dy(), w, h)
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a != 0xffff || r != g || g != bl || r != 0 && r != 0xffff {
				return fmt.Errorf("pixel (%d,%d) is not pure black or white", x-b.Min.X, y-b.Min.Y)
			}
		}
	}
	return nil
}

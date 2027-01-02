package dither

import (
	"bytes"
	"image"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/cr2007/go-opendisplay/internal/onepass"
)

// plainDither is Dither with each step on the whole picture, one after the other.
func plainDither(img image.Image, p Palette, o Options) []uint8 {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	pix, out := make([]byte, 3*w*h), make([]uint8, w*h)
	toRGB(pix, img, 0)
	snap := make([]uint16, w*h)
	if o.Snap {
		snap = snapScan(pix, p)
	}
	if all := allSnapped(snap); all != nil {
		return all
	}
	var anchors []anchor
	if o.Anchor {
		anchors = anchorMapping(p)
	}
	if needsPreprocess(o) || anchors != nil {
		preprocess(pix, make([][3]float64, w*h), p, o, anchors)
	}
	if kernel := kernels[o.Mode]; o.Mode == Dizzy {
		out = dizzyDither(pix, w, h, p.srgb, snap)
	} else if kernel != nil {
		out = scatterDiffusion(pix, w, h, p.srgb, snap, kernel, o.Serpentine)
	} else {
		dispatch(w, p.srgb, o)(0, out, pix, snap)
	}
	if o.DBS != nil {
		dbsRefine(pix, w, h, p.srgb, out, snap, *o.DBS)
	}
	return out
}

// allSnapped returns the ink index of each pixel of snap, or nil when a pixel has no ink.
func allSnapped(snap []uint16) []uint8 {
	if slices.Contains(snap, 0) {
		return nil
	}
	all := make([]uint8, len(snap))
	for i, s := range snap {
		all[i] = uint8(s - 1)
	}
	return all
}

// drawParts returns a picture with some parts of inks only, from top to bottom. Half of
// the parts end at the end of a band.
func drawParts(r *rand.Rand, w, h int, p Palette) *image.RGBA {
	var inks [][3]uint8
	for _, e := range p.entries {
		if e.isInk() {
			inks = append(inks, e.nominal)
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	kind, left := 0, 0
	for y := range h {
		if left == 0 {
			kind, left = r.IntN(4), 1+r.IntN(3*bandRows)
			left += r.IntN(2) * (bandRows - 1 - (y+left-1)%bandRows)
		}
		left--
		for x := range w {
			c := [3]uint8{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256))}
			most := kind == 2 && r.IntN(9) > 0
			if kind < 2 || most {
				c = inks[r.IntN(len(inks))]
			}
			copy(img.Pix[y*img.Stride+4*x:], append(c[:], 255))
		}
	}
	return img
}

// FuzzBandsMatchPlain compares Dither, which works in bands on some threads, with
// plainDither: all modes and options, and a picture whose rows are made in Dither.
func FuzzBandsMatchPlain(f *testing.F) {
	for seed := range uint64(80) {
		f.Add(seed, uint8(seed*37), uint8(seed*53), uint8(seed))
	}
	palettes := map[string]Palette{}
	g, _ := readGolden(new(testing.T))
	for name := range g.Palettes {
		palettes[name] = loadTestPalette(new(testing.T), name)
	}
	names := slices.Sorted(maps.Keys(palettes))
	f.Fuzz(func(t *testing.T, seed uint64, w8, h8, mode uint8) {
		r := rand.New(rand.NewPCG(seed, 5))
		p := palettes[names[r.IntN(len(names))]]
		// Step 1: Select the options. Each one has its default in half of the runs.
		o := DefaultOptions()
		o.Mode, o.Serpentine, o.Snap, o.Anchor = Mode(int(mode)%len(modeNames)), r.IntN(4) > 0, r.IntN(4) > 0, r.IntN(4) > 0
		for _, v := range []*float64{&o.Tone, &o.Gamut, &o.Shadows, &o.Highlights, &o.Exposure, &o.Saturation} {
			if r.IntN(2) == 0 {
				*v = 0.1 + r.Float64()*0.9
			}
		}
		w, h := 1+int(w8), 1+int(h8)
		if r.IntN(6) == 0 {
			d := DefaultDBSParams()
			d.MaxPasses = 1
			o.DBS, w, h = &d, 1+w/16, 1+h/3
		}
		// Step 2: Draw the picture, and give it to Dither as one of four types.
		src := drawParts(r, w, h, p)
		var img image.Image = src
		switch r.IntN(6) {
		case 0:
			for i := 3; i < len(src.Pix); i += 4 * (1 + r.IntN(40)) {
				copy(src.Pix[i-3:], []byte{9, 50, 7, 90})
			}
		case 1:
			img = &image.NRGBA{Pix: src.Pix, Stride: src.Stride, Rect: src.Rect}
		default:
			late := &image.RGBA{Stride: src.Stride, Rect: src.Rect}
			img = &onepass.Picture{RGBA: late, Threads: 1 + r.IntN(4), Rows: func() func(out *image.RGBA, y0, y1 int) {
				return func(out *image.RGBA, y0, y1 int) { copy(out.Pix, src.Pix[y0*src.Stride:y1*src.Stride]) }
			}}
		}
		want := plainDither(src, p, o)
		got, err := Dither(img, p, o)
		if err != nil || !bytes.Equal(got.Pix, want) {
			t.Fatalf("%T %dx%d, options %+v: not as one step after the other: %v", img, w, h, o, err)
		}
	})
}

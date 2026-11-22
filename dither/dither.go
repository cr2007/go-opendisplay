// Package dither is a Go port of the epaper-dithering 7.0.1 Rust core. It maps an image
// to the palette of an e-paper panel and gives output identical to the Rust library.
package dither

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/cr2007/go-opendisplay/internal/par"
)

// Mode is a dithering algorithm. The zero value is Burkes, the default.
type Mode int

const (
	Burkes  Mode = iota
	None         // nearest colour, no dithering: for graphics that are already quantised
	Ordered      // 4x4 Bayer
	FloydSteinberg
	Atkinson
	Stucki
	Sierra
	SierraLite
	JarvisJudiceNinke
	Dizzy // error diffusion in pseudo-random order; ignores Serpentine
)

var modeNames = [...]string{"burkes", "none", "ordered", "floyd_steinberg", "atkinson", "stucki", "sierra", "sierra_lite", "jarvis_judice_ninke", "dizzy"}

// String returns the snake_case name that the Python and Rust libraries use.
func (m Mode) String() string {
	if m < 0 || int(m) >= len(modeNames) {
		return fmt.Sprintf("Mode(%d)", int(m))
	}
	return modeNames[m]
}

// ParseMode returns the mode with this snake_case name, for example "floyd_steinberg".
func ParseMode(name string) (Mode, error) {
	for i, n := range modeNames {
		if n == name {
			return Mode(i), nil
		}
	}
	return 0, fmt.Errorf("unknown dither mode: %q", name)
}

// DBSParams sets Direct Binary Search refinement. DBS is slow: seconds on a full panel.
type DBSParams struct {
	ViewingDistanceCM float64 // distance from viewer to panel; default 40
	PPI               float64 // panel pixel density; default 127
	MaxPasses         int     // upper bound on full-image passes; default 10
}

// DefaultDBSParams returns the Python defaults.
func DefaultDBSParams() DBSParams { return DBSParams{ViewingDistanceCM: 40, PPI: 127, MaxPasses: 10} }

// Options control Dither. Start from DefaultOptions: the zero value is not the default.
//
// The pipeline is exposure, saturation, shadows and highlights, tone, anchor, gamut,
// match and diffuse, then DBS. Each step does nothing at its identity value. Snap is
// decided on the input image, before all steps.
type Options struct {
	Mode       Mode
	Serpentine bool       // alternate the row direction for error diffusion
	Exposure   float64    // linear multiplier; 1 = no change
	Saturation float64    // OKLab chroma multiplier; 1 = no change, 0 = grey
	Shadows    float64    // shadow lift, 0 (off) to 1
	Highlights float64    // highlight compression, 0 (off) to 1
	Tone       float64    // black-point lift onto the panel's darkest entry, 0 (off) to 1
	Gamut      float64    // pull out-of-gamut colours toward the palette, 0 (off) to 1
	DBS        *DBSParams // nil = no DBS refinement
	Anchor     bool       // map each named ink's nominal onto its measured appearance
	Snap       bool       // a pixel equal to an ink's nominal takes that ink, undithered
}

// DefaultOptions returns the Python DitherOptions defaults.
func DefaultOptions() Options {
	return Options{Mode: Burkes, Serpentine: true, Exposure: 1, Saturation: 1, Anchor: true, Snap: true}
}

// Dither maps img to the palette p. The result's palette is p.Preview(). Alpha is
// composited onto white.
func Dither(img image.Image, p Palette, o Options) (*image.Paletted, error) {
	if len(p.entries) == 0 {
		return nil, errors.New("dither: empty palette; use LoadPalette")
	}
	if o.Mode < 0 || int(o.Mode) >= len(modeNames) {
		return nil, fmt.Errorf("dither: unknown mode %d", int(o.Mode))
	}
	for _, s := range []struct {
		name string
		v    float64
	}{{"tone", o.Tone}, {"gamut", o.Gamut}} {
		if !(s.v >= 0 && s.v <= 1) {
			return nil, fmt.Errorf("dither: %s must be from 0.0 to 1.0, got %v", s.name, s.v)
		}
	}
	if d := o.DBS; d != nil {
		for _, f := range []struct {
			name string
			v    float64
		}{{"ppi", d.PPI}, {"viewing_distance_cm", d.ViewingDistanceCM}} {
			if !(f.v > 0) || math.IsInf(f.v, 0) {
				return nil, fmt.Errorf("dither: DBS %s must be finite and greater than 0, got %v", f.name, f.v)
			}
		}
		if d.MaxPasses < 0 {
			return nil, fmt.Errorf("dither: DBS max passes must be >= 0, got %d", d.MaxPasses)
		}
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("dither: empty image")
	}
	out := image.NewPaletted(image.Rect(0, 0, w, h), p.Preview())
	out.Pix = ditherRGB(toRGB(img), w, h, p, o)
	return out, nil
}

// toRGB flattens img to RGB bytes, compositing alpha onto white like composite.rs.
func toRGB(img image.Image) []byte {
	b := img.Bounds()
	pix := make([]byte, 0, b.Dx()*b.Dy()*3)
	rgba, _ := img.(*image.RGBA)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			// Fast path: an opaque RGBA pixel converts to itself, and At would allocate.
			if rgba != nil {
				if p := rgba.Pix[rgba.PixOffset(x, y):][:4]; p[3] == 0xff {
					pix = append(pix, p[0], p[1], p[2])
					continue
				}
			}
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A == 0xff {
				pix = append(pix, c.R, c.G, c.B)
				continue
			}
			a := float64(c.A) / 255.0
			inv := 1.0 - a
			for _, v := range [3]uint8{c.R, c.G, c.B} {
				pix = append(pix, toByte(float64(float64(v)*a)+float64(255.0*inv)))
			}
		}
	}
	return pix
}

func needsPreprocess(o Options) bool {
	return math.Abs(o.Exposure-1) > 1e-9 || math.Abs(o.Saturation-1) > 1e-9 ||
		o.Shadows > 0 || o.Highlights > 0 || o.Tone > 0 || o.Gamut > 0
}

// snapMask returns, per pixel, the ink index plus one when the pixel equals that ink's
// nominal, else 0. It returns nil when the palette has no inks.
func snapMask(pix []byte, p Palette) []uint16 {
	type ink struct {
		i       int
		nominal [3]uint8
	}
	var inks []ink
	for i, e := range p.entries {
		if e.isInk() {
			inks = append(inks, ink{i, e.nominal})
		}
	}
	if len(inks) == 0 {
		return nil
	}
	mask := make([]uint16, len(pix)/3)
	for i := range mask {
		c := [3]uint8{pix[3*i], pix[3*i+1], pix[3*i+2]}
		for _, k := range inks {
			if k.nominal == c {
				mask[i] = uint16(k.i) + 1
				break
			}
		}
	}
	return mask
}

func ditherRGB(pix []byte, w, h int, p Palette, o Options) []uint8 {
	var snap []uint16
	if o.Snap {
		snap = snapMask(pix, p)
	}
	if snap != nil {
		all := make([]uint8, len(snap))
		for i, s := range snap {
			if s == 0 {
				all = nil
				break
			}
			all[i] = uint8(s - 1)
		}
		if all != nil {
			return all
		}
	}
	var anchors []anchor
	if o.Anchor {
		anchors = anchorMapping(p)
	}
	if needsPreprocess(o) || anchors != nil {
		pal := make([][3]float64, len(p.srgb))
		for i, c := range p.srgb {
			pal[i] = linearRGB(c)
		}
		lin := make([][3]float64, w*h)
		out := make([]byte, 3*w*h)
		// Every step maps each pixel on its own, so chunks of pixels run in parallel.
		par.For(w*h, func(lo, hi int) {
			lin := lin[lo:hi]
			for i := range lin {
				j := 3 * (lo + i)
				lin[i] = linearRGB([3]uint8{pix[j], pix[j+1], pix[j+2]})
			}
			applyExposure(lin, o.Exposure)
			adjustSaturation(lin, o.Saturation)
			applyShadowsHighlights(lin, o.Shadows, o.Highlights)
			compressDynamicRange(lin, pal, math.Min(o.Tone, 1))
			if anchors != nil {
				anchorMap(lin, anchors)
			}
			gamutCompress(lin, pal, math.Min(o.Gamut, 1))
			for i, c := range lin {
				j := 3 * (lo + i)
				out[j], out[j+1], out[j+2] = linearToByte(c[0]), linearToByte(c[1]), linearToByte(c[2])
			}
		})
		pix = out
	}
	idx := dispatch(pix, w, h, p.srgb, snap, o)
	if o.DBS != nil {
		dbsRefine(pix, w, h, p.srgb, idx, snap, *o.DBS)
	}
	return idx
}

func dispatch(pix []byte, w, h int, pal [][3]uint8, snap []uint16, o Options) []uint8 {
	switch o.Mode {
	case None:
		return orderedDither(pix, w, pal, snap, false)
	case Ordered:
		return orderedDither(pix, w, pal, snap, true)
	case Dizzy:
		return dizzyDither(pix, w, h, pal, snap)
	}
	return errorDiffusion(pix, w, h, pal, snap, kernels[o.Mode], o.Serpentine)
}

func paletteLab(pal [][3]uint8) []oklab {
	out := make([]oklab, len(pal))
	for i, c := range pal {
		out[i] = rgbToOklab(linearRGB(c))
	}
	return out
}

// bayer4 holds zero-mean 4x4 Bayer thresholds, indexed [y%4][x%4].
var bayer4 = [4][4]float64{
	{-0.46875, 0.03125, -0.34375, 0.15625},
	{0.28125, -0.21875, 0.40625, -0.09375},
	{-0.28125, 0.21875, -0.40625, 0.09375},
	{0.46875, -0.03125, 0.34375, -0.15625},
}

// orderedDither is ordered Bayer dithering, or plain nearest-colour mapping when bayer is
// false (direct_map in algorithms.rs).
func orderedDither(pix []byte, w int, pal [][3]uint8, snap []uint16, bayer bool) []uint8 {
	plab := paletteLab(pal)
	luts := [][256]float64{srgbLUT}
	if bayer {
		spread := 1.0
		gray := len(pal) >= 3
		for _, c := range pal {
			gray = gray && c[0] == c[1] && c[1] == c[2]
		}
		if gray {
			spread = 1.0 / float64(len(pal)-1)
		}
		luts = make([][256]float64, 16)
		for t := range luts {
			th := float64(bayer4[t/4][t%4] * spread)
			for v := range luts[t] {
				luts[t][v] = srgbFractionToLinear(clamp(float64(v)/255.0+th, 0, 1))
			}
		}
	}
	out := make([]uint8, len(pix)/3)
	for i := range out {
		if snap != nil && snap[i] != 0 {
			out[i] = uint8(snap[i] - 1)
			continue
		}
		lut := &luts[0]
		if bayer {
			lut = &luts[(i/w%4)*4+i%w%4]
		}
		c := [3]float64{lut[pix[3*i]], lut[pix[3*i+1]], lut[pix[3*i+2]]}
		out[i] = uint8(nearest(rgbToOklab(c), plab))
	}
	return out
}

type kernelTap struct {
	dx, dy int
	w      float64
}

var kernels = map[Mode][]kernelTap{
	FloydSteinberg: {{1, 0, 7.0 / 16}, {-1, 1, 3.0 / 16}, {0, 1, 5.0 / 16}, {1, 1, 1.0 / 16}},
	Atkinson:       {{1, 0, 1.0 / 8}, {2, 0, 1.0 / 8}, {-1, 1, 1.0 / 8}, {0, 1, 1.0 / 8}, {1, 1, 1.0 / 8}, {0, 2, 1.0 / 8}},
	Burkes: {{1, 0, 8.0 / 32}, {2, 0, 4.0 / 32}, {-2, 1, 2.0 / 32}, {-1, 1, 4.0 / 32}, {0, 1, 8.0 / 32},
		{1, 1, 4.0 / 32}, {2, 1, 2.0 / 32}},
	Stucki: {{1, 0, 8.0 / 42}, {2, 0, 4.0 / 42}, {-2, 1, 2.0 / 42}, {-1, 1, 4.0 / 42}, {0, 1, 8.0 / 42},
		{1, 1, 4.0 / 42}, {2, 1, 2.0 / 42}, {-2, 2, 1.0 / 42}, {-1, 2, 2.0 / 42}, {0, 2, 4.0 / 42},
		{1, 2, 2.0 / 42}, {2, 2, 1.0 / 42}},
	Sierra: {{1, 0, 5.0 / 32}, {2, 0, 3.0 / 32}, {-2, 1, 2.0 / 32}, {-1, 1, 4.0 / 32}, {0, 1, 5.0 / 32},
		{1, 1, 4.0 / 32}, {2, 1, 2.0 / 32}, {-1, 2, 2.0 / 32}, {0, 2, 3.0 / 32}, {1, 2, 2.0 / 32}},
	SierraLite: {{1, 0, 2.0 / 4}, {-1, 1, 1.0 / 4}, {0, 1, 1.0 / 4}},
	JarvisJudiceNinke: {{1, 0, 7.0 / 48}, {2, 0, 5.0 / 48}, {-2, 1, 3.0 / 48}, {-1, 1, 5.0 / 48},
		{0, 1, 7.0 / 48}, {1, 1, 5.0 / 48}, {2, 1, 3.0 / 48}, {-2, 2, 1.0 / 48}, {-1, 2, 3.0 / 48},
		{0, 2, 5.0 / 48}, {1, 2, 3.0 / 48}, {2, 2, 1.0 / 48}},
}

// matchCache remembers the nearest palette index of recently matched sRGB bytes. The
// match is a pure function of the three rounded bytes, so a hit returns the exact result
// and skips three cube roots. It is direct-mapped: a new key replaces the old one.
type matchCache struct {
	keys [1 << matchCacheBits]uint32 // rgb24 | 1<<24, or 0 when empty
	vals [1 << matchCacheBits]uint8
}

const matchCacheBits = 14

func (m *matchCache) nearest(rgb [3]uint8, plab []oklab) int {
	key := uint32(rgb[0])<<16 | uint32(rgb[1])<<8 | uint32(rgb[2]) | 1<<24
	slot := key * 0x9E3779B1 >> (32 - matchCacheBits)
	if m.keys[slot] == key {
		return int(m.vals[slot])
	}
	best := nearest(rgbToOklab(linearRGB(rgb)), plab)
	m.keys[slot], m.vals[slot] = key, uint8(best)
	return best
}

// quantize matches one working-buffer pixel and returns its index and its error in sRGB.
func quantize(buf []float64, plab []oklab, pal [][3]uint8, mc *matchCache) (int, [3]float64) {
	var s [3]float64
	var rgb [3]uint8
	for k := range s {
		s[k] = clamp(buf[k], 0, 255)
		rgb[k] = uint8(math.Round(s[k]))
	}
	best := mc.nearest(rgb, plab)
	c := pal[best]
	return best, [3]float64{s[0] - float64(c[0]), s[1] - float64(c[1]), s[2] - float64(c[2])}
}

func workBuffer(pix []byte) []float64 {
	buf := make([]float64, len(pix))
	for i, v := range pix {
		buf[i] = float64(v)
	}
	return buf
}

func errorDiffusion(pix []byte, w, h int, pal [][3]uint8, snap []uint16, kernel []kernelTap, serpentine bool) []uint8 {
	plab := paletteLab(pal)
	buf := workBuffer(pix)
	mc := new(matchCache)
	out := make([]uint8, w*h)
	for y := range h {
		reverse := serpentine && y%2 == 1
		for xi := range w {
			x := xi
			if reverse {
				x = w - 1 - xi
			}
			i := y*w + x
			if snap != nil && snap[i] != 0 {
				out[i] = uint8(snap[i] - 1)
				continue
			}
			best, e := quantize(buf[3*i:3*i+3], plab, pal, mc)
			out[i] = uint8(best)
			for _, t := range kernel {
				dx := t.dx
				if reverse {
					dx = -dx
				}
				nx, ny := x+dx, y+t.dy
				if nx >= 0 && nx < w && ny < h {
					n := 3 * (ny*w + nx)
					for k := range e {
						buf[n+k] += float64(e[k] * t.w)
					}
				}
			}
		}
	}
	return out
}

// Dizzy traversal tables. Frozen: changing them changes every image this mode produces.
var (
	dizzyOdd = [5]uint64{0x2545_F491, 0x9E37_79B1, 0x85EB_CA6B, 0xC2B2_AE35, 0x27D4_EB2F}
	dizzyXor = [5]uint64{0x1656_67B1, 0xD3A2_646C, 0xFD70_46C5, 0xB55A_4F09, 0x1B87_3593}
)

var dizzyNeighbours = [8]kernelTap{
	{0, -1, 1.0}, {-1, 0, 1.0}, {1, 0, 1.0}, {0, 1, 1.0},
	{-1, -1, 0.1}, {1, -1, 0.1}, {-1, 1, 0.1}, {1, 1, 0.1},
}

func dizzyDither(pix []byte, w, h int, pal [][3]uint8, snap []uint16) []uint8 {
	plab := paletteLab(pal)
	buf := workBuffer(pix)
	mc := new(matchCache)
	n := w * h
	out := make([]uint8, n)
	done := make([]bool, n)
	for i, s := range snap {
		if s != 0 {
			out[i], done[i] = uint8(s-1), true
		}
	}
	bits := 0
	for 1<<bits < n {
		bits++
	}
	mask := uint64(1)<<bits - 1
	for j := uint64(0); j <= mask; j++ {
		q := j
		for r := range dizzyOdd {
			q = q * dizzyOdd[r] & mask
			q ^= dizzyXor[r] & mask
		}
		i := int(q)
		if i >= n || done[i] {
			continue
		}
		best, e := quantize(buf[3*i:3*i+3], plab, pal, mc)
		out[i], done[i] = uint8(best), true
		x, y := i%w, i/w
		inside := func(t kernelTap) (int, bool) {
			nx, ny := x+t.dx, y+t.dy
			if nx < 0 || nx >= w || ny < 0 || ny >= h || done[ny*w+nx] {
				return 0, false
			}
			return ny*w + nx, true
		}
		denom := 0.0
		for _, t := range dizzyNeighbours {
			if _, ok := inside(t); ok {
				denom += t.w
			}
		}
		if denom == 0 {
			continue // every neighbour is done, so the error is dropped (as in Rust)
		}
		for _, t := range dizzyNeighbours {
			if ni, ok := inside(t); ok {
				share := t.w / denom
				for k := range e {
					buf[3*ni+k] += float64(e[k] * share)
				}
			}
		}
	}
	return out
}

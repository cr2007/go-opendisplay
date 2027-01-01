// Package dither is a Go port of the epaper-dithering 7.0.1 Rust core. It maps an image
// to the palette of an e-paper panel and gives output identical to the Rust library.
package dither

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/bits"
	"slices"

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
	if err := checkOptions(p, o); err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("dither: empty image")
	}
	// Step 1: Map the pixels: with o.Snap, a paletted image of inks by its palette, else as RGB.
	pix := snapPaletted(img, p, o)
	if pix == nil {
		pix = ditherRGB(toRGB(img), w, h, p, o)
	}
	return &image.Paletted{Pix: pix, Stride: w, Rect: image.Rect(0, 0, w, h), Palette: p.Preview()}, nil
}

// snapPaletted returns the ink index of each pixel when o.Snap is set and img
// is an *image.Paletted whose used colours are all opaque inks, else nil.
func snapPaletted(img image.Image, p Palette, o Options) []uint8 {
	src, ok := img.(*image.Paletted)
	if !ok || !o.Snap {
		return nil
	}
	rgb := make([]byte, 3*len(src.Palette))
	for i, c := range src.Palette {
		n := color.NRGBAModel.Convert(c).(color.NRGBA)
		rgb[3*i], rgb[3*i+1], rgb[3*i+2] = n.R, n.G, n.B
	}
	ink := snapMask(rgb, p)
	if ink == nil {
		return nil
	}
	for i, c := range src.Palette {
		if _, _, _, a := c.RGBA(); a != 0xffff {
			ink[i] = 0
		}
	}
	var lut [256]uint16
	copy(lut[:], ink)
	w, h := src.Rect.Dx(), src.Rect.Dy()
	out := make([]uint8, 0, w*h)
	for y := range h {
		for _, c := range src.Pix[y*src.Stride:][:w] {
			if lut[c] == 0 {
				return nil
			}
			out = append(out, uint8(lut[c]-1))
		}
	}
	return out
}

// checkOptions returns an error for an empty palette, an unknown mode or a bad
// exposure, tone, gamut or DBS option. It does not check saturation, shadows or highlights.
func checkOptions(p Palette, o Options) error {
	if len(p.entries) == 0 {
		return errors.New("dither: empty palette; use LoadPalette")
	}
	if o.Mode < 0 || int(o.Mode) >= len(modeNames) {
		return fmt.Errorf("dither: unknown mode %d", int(o.Mode))
	}
	if !(o.Exposure > 0) {
		return fmt.Errorf("dither: exposure must be above 0, got %v; start from DefaultOptions", o.Exposure)
	}
	for _, s := range []struct {
		name string
		v    float64
	}{{"tone", o.Tone}, {"gamut", o.Gamut}} {
		if !(s.v >= 0 && s.v <= 1) {
			return fmt.Errorf("dither: %s must be from 0.0 to 1.0, got %v", s.name, s.v)
		}
	}
	if o.DBS != nil {
		return checkDBS(*o.DBS)
	}
	return nil
}

func checkDBS(d DBSParams) error {
	for _, f := range []struct {
		name string
		v    float64
	}{{"ppi", d.PPI}, {"viewing_distance_cm", d.ViewingDistanceCM}} {
		if !(f.v > 0) || math.IsInf(f.v, 0) {
			return fmt.Errorf("dither: DBS %s must be finite and greater than 0, got %v", f.name, f.v)
		}
	}
	if d.MaxPasses < 0 {
		return fmt.Errorf("dither: DBS max passes must be >= 0, got %d", d.MaxPasses)
	}
	if r := dbsTruncation * eyeSigmaPx(dbsAlphaChroma, d); r > dbsMaxRadius {
		return fmt.Errorf("dither: DBS ppi %v at %v cm needs a blur radius of %.0f pixels; the limit is %d", d.PPI, d.ViewingDistanceCM, r, dbsMaxRadius)
	}
	return nil
}

// toRGB returns the pixels of img as RGB bytes, with alpha put on white.
func toRGB(img image.Image) []byte {
	b := img.Bounds()
	w := b.Dx()
	pix := make([]byte, 3*w*b.Dy())
	rgba, _ := img.(*image.RGBA)
	for y := range b.Dy() {
		row := pix[3*w*y:][:3*w]
		if rgba != nil && opaqueRow(row, rgba.Pix[y*rgba.Stride:][:4*w]) {
			continue
		}
		for x := range w {
			c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			a := float64(c.A) / 255.0
			inv := 1.0 - a
			for i, v := range [3]uint8{c.R, c.G, c.B} {
				if c.A != 0xff {
					v = toByte(float64(float64(v)*a) + float64(255.0*inv))
				}
				row[3*x+i] = v
			}
		}
	}
	return pix
}

// opaqueRow copies the RGBA pixels of src to the RGB pixels of dst. It returns
// false when a pixel is not opaque.
func opaqueRow(dst, src []byte) bool {
	const alpha = 0xff000000ff000000
	for ; len(src) >= 12; dst, src = dst[6:], src[8:] {
		v := binary.LittleEndian.Uint64(src)
		if v&alpha != alpha {
			return false
		}
		binary.LittleEndian.PutUint64(dst, v&0xffffff|v>>8&0xffffff000000)
	}
	for ; len(src) > 0; dst, src = dst[3:], src[4:] {
		if src[3] != 0xff {
			return false
		}
		copy(dst, src[:3])
	}
	return true
}

// needsPreprocess reports whether an option of o, other than Anchor, changes the
// pixels before the match.
func needsPreprocess(o Options) bool {
	return math.Abs(o.Exposure-1) > 1e-9 || math.Abs(o.Saturation-1) > 1e-9 ||
		o.Shadows > 0 || o.Highlights > 0 || o.Tone > 0 || o.Gamut > 0
}

// snapMask returns, for each pixel, 1 plus the index of the ink whose nominal
// colour it has, or 0. It returns nil when p has no ink (ADR 9 item 8i).
func snapMask(pix []byte, p Palette) []uint16 {
	var has [3][256]uint64
	inks := false
	for i, e := range p.entries {
		if e.isInk() {
			inks = true
			for c, v := range e.nominal {
				has[c][v] |= 1 << (i % 64)
			}
		}
	}
	if !inks {
		return nil
	}
	mask := make([]uint16, len(pix)/3)
	red := &has[0]
	for i := 0; i < len(mask); {
		q := pix[3*i:]
		if len(q) >= 12 && red[q[0]]|red[q[3]]|red[q[6]]|red[q[9]] == 0 {
			i += 4
			continue
		}
		if h := red[q[0]] & has[1][q[1]] & has[2][q[2]]; h != 0 {
			mask[i] = inkIn(h, [3]uint8(q), p.entries)
		}
		i++
	}
	return mask
}

// inkIn returns 1 plus the index of the ink with the nominal colour c, or 0.
// Bit i%64 of h is set for each entry i to check.
func inkIn(h uint64, c [3]uint8, entries []paletteEntry) uint16 {
	for ; h != 0; h &= h - 1 {
		for i := bits.TrailingZeros64(h); i < len(entries); i += 64 {
			if e := &entries[i]; e.nominal == c && e.isInk() {
				return uint16(i) + 1
			}
		}
	}
	return 0
}

func ditherRGB(pix []byte, w, h int, p Palette, o Options) []uint8 {
	var snap []uint16
	if o.Snap {
		snap = snapMask(pix, p)
	}
	if all := allSnapped(snap); all != nil {
		return all
	}
	// Step 1: Preprocess the pixels for the options and the ink anchors.
	var anchors []anchor
	if o.Anchor {
		anchors = anchorMapping(p)
	}
	if needsPreprocess(o) || anchors != nil {
		pix = preprocess(pix, p, o, anchors)
	}
	idx := dispatch(pix, w, h, p.srgb, snap, o)
	if o.DBS != nil {
		dbsRefine(pix, w, h, p.srgb, idx, snap, *o.DBS)
	}
	return idx
}

// allSnapped returns the ink index of each pixel of snap, or nil when snap is
// nil or a pixel has no ink.
func allSnapped(snap []uint16) []uint8 {
	if snap == nil || slices.Contains(snap, 0) {
		return nil
	}
	all := make([]uint8, len(snap))
	for i, s := range snap {
		all[i] = uint8(s - 1)
	}
	return all
}

// preprocess returns pix after the exposure, saturation, shadow, highlight, tone,
// anchor and gamut steps of o, in parallel chunks.
func preprocess(pix []byte, p Palette, o Options, anchors []anchor) []byte {
	pal := make([][3]float64, len(p.srgb))
	for i, c := range p.srgb {
		pal[i] = linearRGB(c)
	}
	n := len(pix) / 3
	lin := make([][3]float64, n)
	out := make([]byte, 3*n)
	par.For(n, func(lo, hi int) {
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
	return out
}

func dispatch(pix []byte, w, h int, pal [][3]uint8, snap []uint16, o Options) []uint8 {
	switch o.Mode {
	case None:
		return directMatch(pix, pal, snap)
	case Ordered:
		return orderedDither(pix, w, pal, snap)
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

var bayer4 = [4][4]float64{
	{-0.46875, 0.03125, -0.34375, 0.15625},
	{0.28125, -0.21875, 0.40625, -0.09375},
	{-0.28125, 0.21875, -0.40625, 0.09375},
	{0.46875, -0.03125, 0.34375, -0.15625},
}

func directMatch(pix []byte, pal [][3]uint8, snap []uint16) []uint8 {
	out := make([]uint8, len(pix)/3)
	m := newMatcher(paletteLab(pal))
	for i := range out {
		if snap != nil && snap[i] != 0 {
			out[i] = uint8(snap[i] - 1)
			continue
		}
		p := (*[3]uint8)(pix[3*i:])
		out[i] = m.match(colorKey(p[0], p[1], p[2]))
	}
	return out
}

// orderedDither maps each pixel to its nearest entry after a 4x4 Bayer
// threshold. A gray palette gets a smaller threshold.
func orderedDither(pix []byte, w int, pal [][3]uint8, snap []uint16) []uint8 {
	spread := 1.0
	gray := len(pal) >= 3
	for _, c := range pal {
		gray = gray && c[0] == c[1] && c[1] == c[2]
	}
	if gray {
		spread = 1.0 / float64(len(pal)-1)
	}
	luts := make([][256]float64, 16)
	blocks := make([][256]uint8, 16)
	for t := range luts {
		th := float64(bayer4[t/4][t%4] * spread)
		for v := range luts[t] {
			luts[t][v] = srgbFractionToLinear(clamp(float64(v)/255.0+th, 0, 1))
			blocks[t][v] = linearBlock(luts[t][v])
		}
	}
	out := make([]uint8, len(pix)/3)
	m := newMatcher(paletteLab(pal))
	for i := range out {
		if snap != nil && snap[i] != 0 {
			out[i] = uint8(snap[i] - 1)
			continue
		}
		t := (i/w%4)*4 + i%w%4
		lut, blk, p := &luts[t], &blocks[t], pix[3*i:][:3]
		out[i] = uint8(m.nearestAt(lut[p[0]], lut[p[1]], lut[p[2]], int(blk[p[0]]), int(blk[p[1]]), int(blk[p[2]])))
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

// quantize returns the entry nearest to the clamped colour p0, p1, p2 and the
// error that the colour leaves.
func quantize(p0, p1, p2 float64, m *matcher, pal [][3]uint8) (best int, e0, e1, e2 float64) {
	s0, s1, s2 := clamp(p0, 0, 255), clamp(p1, 0, 255), clamp(p2, 0, 255)
	best = m.nearest(roundByte(s0), roundByte(s1), roundByte(s2))
	c := pal[best]
	return best, s0 - float64(c[0]), s1 - float64(c[1]), s2 - float64(c[2])
}

func workBuffer(pix []byte) []float64 {
	buf := make([]float64, len(pix))
	for i, v := range pix {
		buf[i] = float64(v)
	}
	return buf
}

// errorDiffusion maps each pixel to its nearest entry and spreads the error by
// kernel. A pixel adds its incoming errors in the order of ADR 9 item 8j.
func errorDiffusion(pix []byte, w, h int, pal [][3]uint8, snap []uint16, kernel []kernelTap, serpentine bool) []uint8 {
	// Step 1: Make a ring of three error rows, with two zero pixels at each end of a row.
	d, taps := newDiffuser(pal, kernel)
	stride := 3 * (w + 4)
	errs := make([]float64, 3*stride)
	sums := make([]float64, stride+1)
	out := make([]uint8, w*h)
	skip := snap
	if snap == nil {
		skip = make([]uint16, w)
	}
	fast := newLanes(w, pal, kernel, serpentine)
	for y := range h {
		if snap != nil {
			skip = snap[y*w:]
		}
		// Step 2: Match the row in parts, if that is possible.
		if fast.row(out[y*w:][:w], pix[3*y*w:][:3*w], skip[:w], errs, y) {
			continue
		}
		// Step 3: Add the errors of the earlier rows to the pixels of the row.
		addTaps(sums[6:][:3*w], pix[3*y*w:][:3*w], errs, y, stride, taps, serpentine)
		// Step 4: Match the pixels one by one.
		d.row(out[y*w:][:w], sums, errs[y%3*stride:][:stride], skip[:w], serpentine && y%2 == 1)
	}
	return out
}

type diffuser struct {
	m    *matcher
	pal  [256][4]float64
	near [2]float64
}

// newDiffuser returns a diffuser, and the taps of kernel that read earlier
// rows, in the order in which a pixel adds them.
func newDiffuser(pal [][3]uint8, kernel []kernelTap) (*diffuser, []kernelTap) {
	d := &diffuser{m: newMatcher(paletteLab(pal))}
	for i, c := range pal {
		d.pal[i] = [4]float64{float64(c[0]), float64(c[1]), float64(c[2])}
	}
	taps := gatherTaps(kernel)
	for taps[len(taps)-1].dy == 0 {
		k := taps[len(taps)-1]
		d.near[k.dx-1], taps = k.w, taps[:len(taps)-1]
	}
	return d, taps
}

// row matches one row, from right to left when reverse is set. sums holds the
// pixels plus the errors of the earlier rows, and errs gets the errors. Both
// have two pixels of space at each end, and sums has one value more.
func (d *diffuser) row(out []uint8, sums, errs []float64, snap []uint16, reverse bool) {
	if d.fastRow(out, sums, errs, snap, reverse) {
		return
	}
	x, step := 0, 1
	if reverse {
		x, step = len(out)-1, -1
	}
	m, w1, w2 := d.m, d.near[0], d.near[1]
	var p0, p1, p2, q0, q1, q2 float64
	for ; uint(x) < uint(len(out)) && uint(x) < uint(len(snap)); x += step {
		s, e := (*[3]float64)(sums[3*x+6:]), (*[3]float64)(errs[3*x+6:])
		if k := snap[x]; k != 0 {
			out[x] = uint8(k - 1)
			*e = [3]float64{}
			q0, q1, q2, p0, p1, p2 = p0, p1, p2, 0, 0, 0
			continue
		}
		// Step 1: Add the errors of the last two pixels, the older one first.
		b0, b1, b2 := s[0]+float64(q0*w2), s[1]+float64(q1*w2), s[2]+float64(q2*w2)
		q0, q1, q2 = p0, p1, p2
		p0, p1, p2 = float64(p0*w1), float64(p1*w1), float64(p2*w1)
		v0, v1, v2 := b0+p0, b1+p1, b2+p2
		// Step 2: Round to bytes: in t, bit 40 is 1, and a half is already added.
		var key uint32
		unsure := narrow
		if !narrow {
			t0, t1, t2 := math.Float64bits(b0+6144.5+p0), math.Float64bits(b1+6144.5+p1), math.Float64bits(b2+6144.5+p2)
			key = spots[t0>>40&2047]<<10 | spots[t1>>40&2047]<<5 | spots[t2>>40&2047]
			unsure = nearHalf(t0) || nearHalf(t1) || nearHalf(t2)
		}
		if unsure {
			key = spot(v0)<<10 | spot(v1)<<5 | spot(v2)
		}
		// Step 3: Match the colour and keep its error.
		best := m.match(key)
		out[x] = best
		c := &d.pal[best]
		p0, p1, p2 = bound(v0)-c[0], bound(v1)-c[1], bound(v2)-c[2]
		e[0], e[1], e[2] = p0, p1, p2
	}
}

// nearHalf reports whether the value plus a half in t, with 40 bits for the
// fraction, is so near to a whole number that its own rounding can be wrong.
func nearHalf(t uint64) bool { return (t+2)<<24 < 4<<24 }

const narrow = bits.UintSize == 32

// bound returns v, at least 0 and at most 255. A 32-bit CPU calls a function
// for each min and max of floats.
func bound(v float64) float64 {
	if narrow {
		return clamp(v, 0, 255)
	}
	return min(max(v, 0), 255)
}

type tapRow struct {
	errs []float64
	w    float64
}

// addTaps sets sums to the bytes of pix plus, for each pixel of row y, the
// errors that taps read from earlier rows, in the order of taps.
func addTaps(sums []float64, pix []byte, errs []float64, y, stride int, taps []kernelTap, serpentine bool) {
	// Step 1: Find the errors that each tap reads. A missing tap has weight 0.
	var t [10]tapRow
	for i := range t {
		t[i].errs = errs[:len(sums)]
		if i < len(taps) {
			k := taps[i]
			t[i] = tapRow{errs[tapOffset(y-k.dy, k.dx, stride, serpentine):][:len(sums)], k.w}
		}
	}
	done := fastSums(sums, pix, t[:len(taps)])
	if done == len(sums) {
		return
	}
	// Step 2: Add three or five taps in one step. pix has its own loop: a 32-bit CPU has few registers.
	sums, pix = sums[done:], pix[done:len(sums)]
	for j, v := range pix[:len(sums)] {
		sums[j] = float64(v)
	}
	for i := 0; i < len(taps); i += 5 {
		a, b, c, d, e := t[i].errs[done:], t[i+1].errs[done:], t[i+2].errs[done:], t[i+3].errs[done:], t[i+4].errs[done:]
		wa, wb, wc, wd, we := t[i].w, t[i+1].w, t[i+2].w, t[i+3].w, t[i+4].w
		if len(taps)-i <= 3 {
			for j := range sums {
				sums[j] = sums[j] + float64(a[j]*wa) + float64(b[j]*wb) + float64(c[j]*wc)
			}
			return
		}
		for j := range sums {
			sums[j] = sums[j] + float64(a[j]*wa) + float64(b[j]*wb) + float64(c[j]*wc) + float64(d[j]*wd) + float64(e[j]*we)
		}
	}
}

// gatherTaps returns the taps of kernel in the order in which a scatter adds
// their errors: by dy, then by dx, from high to low.
func gatherTaps(kernel []kernelTap) []kernelTap {
	taps := slices.Clone(kernel)
	slices.Reverse(taps)
	return taps
}

// tapOffset returns where a tap with offset dx reads row sy in the error ring,
// relative to the column of the pixel.
func tapOffset(sy, dx, stride int, serpentine bool) int {
	if serpentine && sy&1 == 1 {
		dx = -dx
	}
	return (sy+3)%3*stride + 3*(2-dx)
}

var (
	dizzyOdd = [5]uint64{0x2545_F491, 0x9E37_79B1, 0x85EB_CA6B, 0xC2B2_AE35, 0x27D4_EB2F}
	dizzyXor = [5]uint64{0x1656_67B1, 0xD3A2_646C, 0xFD70_46C5, 0xB55A_4F09, 0x1B87_3593}
)

var dizzyNeighbours = [8]kernelTap{
	{0, -1, 1.0}, {-1, 0, 1.0}, {1, 0, 1.0}, {0, 1, 1.0},
	{-1, -1, 0.1}, {1, -1, 0.1}, {-1, 1, 0.1}, {1, 1, 0.1},
}

// dizzyDither maps the pixels in the fixed order of dizzyIndex and spreads
// each error to the neighbours that are not done.
func dizzyDither(pix []byte, w, h int, pal [][3]uint8, snap []uint16) []uint8 {
	m := newMatcher(paletteLab(pal))
	buf := workBuffer(pix)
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
		i := dizzyIndex(j, mask)
		if i >= n || done[i] {
			continue
		}
		best, e0, e1, e2 := quantize(buf[3*i], buf[3*i+1], buf[3*i+2], m, pal)
		out[i], done[i] = uint8(best), true
		dizzySpread(buf, done, w, h, i, [3]float64{e0, e1, e2})
	}
	return out
}

// dizzyIndex returns entry q of a fixed permutation of 0 to mask.
func dizzyIndex(q, mask uint64) int {
	for r := range dizzyOdd {
		q = q * dizzyOdd[r] & mask
		q ^= dizzyXor[r] & mask
	}
	return int(q)
}

func dizzySpread(buf []float64, done []bool, w, h, i int, e [3]float64) {
	x, y := i%w, i/w
	var near [len(dizzyNeighbours)]int
	denom := 0.0
	for k, t := range dizzyNeighbours {
		nx, ny := x+t.dx, y+t.dy
		near[k] = -1
		if nx >= 0 && nx < w && ny >= 0 && ny < h && !done[ny*w+nx] {
			near[k] = ny*w + nx
			denom += t.w
		}
	}
	if denom == 0 {
		return
	}
	for k, t := range dizzyNeighbours {
		if ni := near[k]; ni >= 0 {
			share := t.w / denom
			for c := range e {
				buf[3*ni+c] += float64(e[c] * share)
			}
		}
	}
}

// roundByte returns math.Round(s) for a value s from 0 to 255 (ADR 9 item 8).
func roundByte(s float64) uint8 {
	return uint8(s + 0.49999999999999994)
}

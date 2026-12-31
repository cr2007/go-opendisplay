package screen

import (
	_ "embed"
	"image"
	"image/draw"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

var (
	//go:embed fonts/TRMNL12-Regular.ttf
	trmnl12 []byte
	//go:embed fonts/TRMNL12-Bold.ttf
	trmnl12Bold []byte
	//go:embed fonts/TRMNL16-Regular.ttf
	trmnl16 []byte
	//go:embed fonts/TRMNL16-Bold.ttf
	trmnl16Bold []byte
	//go:embed fonts/TRMNL21-Regular.ttf
	trmnl21 []byte
	//go:embed fonts/TRMNL21-Bold.ttf
	trmnl21Bold []byte
	//go:embed fonts/Inter.ttf
	inter []byte
	//go:embed fonts/Inter-Bold.ttf
	interBold []byte
)

// Font is a typeface: an embedded one, or one from [NewFont] or [NewFonts].
// Use it as a pointer: do not copy a Font.
type Font struct {
	file   *[]byte
	parse  sync.Once
	parsed *opentype.Font
	inter  bool
	caller bool
	meter  *cffMeter
}

const maxEm = 16

// load gives the parsed font. It parses an embedded file at first use and panics on a bad file.
func (f *Font) load() *opentype.Font {
	f.parse.Do(func() {
		if f.caller {
			return
		}
		p, err := opentype.Parse(*f.file)
		if err != nil {
			panic(err)
		}
		f.parsed = p
	})
	return f.parsed
}

// The fonts of the TRMNL bundle. The TRMNL fonts are pixel fonts: use them
// at their design size (12, 16 or 21 px) for crisp glyphs.
var (
	TRMNL12     = &Font{file: &trmnl12}
	TRMNL12Bold = &Font{file: &trmnl12Bold}
	TRMNL16     = &Font{file: &trmnl16}
	TRMNL16Bold = &Font{file: &trmnl16Bold}
	TRMNL21     = &Font{file: &trmnl21}
	TRMNL21Bold = &Font{file: &trmnl21Bold}
	Inter       = &Font{file: &inter, inter: true}
	InterBold   = &Font{file: &interBold, inter: true}
)

// Style is a font at a size in px with a CSS line-height in px.
//
// Fallback lists the styles for the runes that Font has no glyph for. A base
// rune and its combining marks use the first of Font and the fallbacks that
// has them all, at that style's Size, on the baseline of this style. A
// fallback glyph starts on a whole px, so a pixel font at its design size or
// an integer multiple of it draws crisp. Kerning applies only inside one
// style. A fallback's own Fallback and LineHeight are not used.
//
// FakeBold draws each glyph of the style a second time 1 px to the right. The
// advance does not change.
//
// A default ignorable code point (such as ZWJ, a bidi mark, a variation
// selector or a soft hyphen) draws with no width and no ink.
type Style struct {
	Font       *Font
	Size       int
	LineHeight int
	Fallback   []Style
	FakeBold   bool
}

// The text styles of the og profile at 1 bit (TRMNL bundle).
var (
	TitleBarText = Style{Font: TRMNL16Bold, Size: 16, LineHeight: 16} // .title_bar .title and .instance
	TitleSmall   = Style{Font: TRMNL16Bold, Size: 16, LineHeight: 16} // .title--small
	TitleBase    = Style{Font: TRMNL21, Size: 21, LineHeight: 21}     // .title
	LabelBase    = Style{Font: TRMNL16Bold, Size: 16, LineHeight: 20} // .label
	LabelSmall   = Style{Font: TRMNL12, Size: 12, LineHeight: 14}     // .label--small
	Description  = Style{Font: TRMNL12, Size: 12, LineHeight: 12}     // .description
	DescLarge    = Style{Font: TRMNL16Bold, Size: 16, LineHeight: 20} // .description--large
)

// face gives a new face of the font at st.Size. The caller can use it from one goroutine.
func (st Style) face() font.Face {
	f, err := opentype.NewFace(st.Font.load(), &opentype.FaceOptions{Size: float64(st.Size), DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	if st.Font.caller {
		return boundedFace{f, st}
	}
	return f
}

type boundedFace struct {
	font.Face
	st Style
}

// Glyph is Face.Glyph, with false for a glyph above maxEm.
func (b boundedFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	if !b.st.fits(r) {
		return image.Rectangle{}, nil, image.Point{}, 0, false
	}
	return b.Face.Glyph(dot, r)
}

// Width is the advance width of s in px.
func (st Style) Width(s string) int {
	pos, _ := st.layout(s)
	return pos[len(pos)-1].Round()
}

// layout gives the pen position of each rune of s and one past the end, and
// the style that draws each rune (glyphStyles). It kerns a glyph only after a
// glyph of the same style; an ignorable rune has no width.
func (st Style) layout(s string) ([]fixed.Int26_6, []uint8) {
	// Step 1: select a style for each rune.
	var buf sfnt.Buffer
	rs := []rune(s)
	styles := st.glyphStyles(&buf, rs)
	// Step 2: move the pen with kerning and advance.
	pos := make([]fixed.Int26_6, len(rs)+1)
	var pen fixed.Int26_6
	var last *Style
	var prev sfnt.GlyphIndex
	for i, r := range rs {
		pos[i] = pen
		if styles[i] == 0 {
			continue
		}
		s := st.pick(styles[i])
		f, ppem := s.Font.load(), fixed.I(s.Size)
		lim := maxEm * ppem
		g, _ := f.GlyphIndex(&buf, r)
		sameFace := last != nil && last.Font == s.Font && last.Size == s.Size
		if sameFace {
			pen += min(max(kern(f, &buf, prev, g, ppem), -lim), lim)
			pos[i] = pen
		}
		if a, err := f.GlyphAdvance(&buf, g, ppem, font.HintingNone); err == nil {
			pen += min(max(a, 0), lim)
		}
		last, prev = s, g
	}
	pos[len(rs)] = pen
	return pos, styles
}

// kern gives the kerning between glyphs a and b, and 0 when the font has none for them or has a
// kern table that makes x/image panic.
func kern(f *opentype.Font, buf *sfnt.Buffer, a, b sfnt.GlyphIndex, ppem fixed.Int26_6) (k fixed.Int26_6) {
	defer func() {
		if recover() != nil {
			k = 0
		}
	}()
	k, _ = f.Kern(buf, a, b, ppem, font.HintingNone)
	return k
}

// fits reports whether the glyph of r is at most maxEm times the size of st in each direction. It
// is false for a glyph that does not load.
func (st Style) fits(r rune) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	var buf sfnt.Buffer
	f, ppem := st.Font.load(), fixed.I(st.Size)
	g, err := f.GlyphIndex(&buf, r)
	if err != nil {
		return false
	}
	load := f.LoadGlyph
	if st.Font.meter != nil {
		load = st.Font.meter.LoadGlyph
	}
	segs, err := load(&buf, g, ppem, nil)
	if err != nil {
		return false
	}
	b, lim := segs.Bounds(), int64(maxEm*ppem)
	return int64(b.Max.X)-int64(b.Min.X) <= lim && int64(b.Max.Y)-int64(b.Min.Y) <= lim
}

// Baseline is the baseline offset from the top of the line box. Like Blink,
// it rounds ascent and descent to whole px and gives the line box the half
// leading (rounded down) above the ascent.
func (st Style) Baseline() int {
	m := st.face().Metrics()
	asc, desc := m.Ascent.Round(), m.Descent.Round()
	lead := st.LineHeight - asc - desc
	return asc + lead>>1
}

// Text draws s with its line box top-left at (x, top) in black (white when
// dark). It returns the advance width.
func (c *Canvas) Text(x, top int, st Style, s string) int {
	m, w := st.mask(x, top, s)
	c.mark(m.Rect.Union(image.Rect(x, top, x+w, top+st.LineHeight)), kindText(st))
	c.paintMask(m, true)
	return w
}

// StrokedText draws s like Text with the framework contrast stroke around
// it: a white ring of 16 text shadows at radius 1.75 px
// (mixins/_shadow-text-stroke.scss). Pixel font text paints without
// antialiasing, so each shadow lands on whole px: the offsets below are the
// 16 shadow offsets rounded to the pixel grid.
func (c *Canvas) StrokedText(x, top int, st Style, s string) int {
	m, w := st.mask(x, top, s)
	ring := image.NewAlpha(m.Rect.Inset(-2))
	for _, d := range ringOffsets {
		for y := m.Rect.Min.Y; y < m.Rect.Max.Y; y++ {
			for x := m.Rect.Min.X; x < m.Rect.Max.X; x++ {
				if m.AlphaAt(x, y).A != 0 {
					ring.Pix[ring.PixOffset(x+d.X, y+d.Y)] = 0xff
				}
			}
		}
	}
	c.mark(ring.Rect, kindText(st))
	c.paintMask(ring, false)
	c.paintMask(m, true)
	return w
}

var ringOffsets = []image.Point{
	{1, 0}, {-1, 0}, {0, 1}, {0, -1},
	{2, 0}, {-2, 0}, {0, 2}, {0, -2}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1},
}

// paintMask sets the ink at each pixel of m that is not zero.
func (c *Canvas) paintMask(m *image.Alpha, ink bool) {
	for y := m.Rect.Min.Y; y < m.Rect.Max.Y; y++ {
		for x := m.Rect.Min.X; x < m.Rect.Max.X; x++ {
			if m.Pix[m.PixOffset(x, y)] != 0 {
				c.set(x, y, ink)
			}
		}
	}
}

// mask gives s as a mask of 0 and 0xff, cut to its ink, and its advance width.
func (st Style) mask(x, top int, s string) (*image.Alpha, int) {
	m, w := st.raster(x, top, s)
	bounds := image.Rectangle{}
	for y := m.Rect.Min.Y; y < m.Rect.Max.Y; y++ {
		for x := m.Rect.Min.X; x < m.Rect.Max.X; x++ {
			i := m.PixOffset(x, y)
			if m.Pix[i] >= 128 {
				m.Pix[i] = 0xff
				bounds = bounds.Union(image.Rect(x, y, x+1, y+1))
			} else {
				m.Pix[i] = 0
			}
		}
	}
	out := image.NewAlpha(bounds)
	draw.Draw(out, bounds, m, bounds.Min, draw.Src)
	return out, w
}

// raster draws s with anti-aliasing at x, with the line top at top.
// It gives the mask and the advance width in px.
func (st Style) raster(x, top int, s string) (*image.Alpha, int) {
	// Step 1: lay out the text.
	base := top + st.Baseline()
	pos, styles := st.layout(s)
	w := pos[len(pos)-1].Ceil()
	// Step 2: make the mask with a margin.
	pad := st.Size
	for _, i := range styles {
		pad = max(pad, st.pick(i).Size)
	}
	m := image.NewAlpha(image.Rect(x-pad, base-2*pad, x+w+pad, base+pad))
	// Step 3: draw each glyph.
	type key struct {
		f    *Font
		size int
	}
	faces := map[key]font.Face{}
	for i, r := range []rune(s) {
		if styles[i] == 0 {
			continue
		}
		rs := st.pick(styles[i])
		dot := fixed.Point26_6{X: fixed.I(x) + pos[i], Y: fixed.I(base)}
		if rs.Font != st.Font || rs.Size != st.Size {
			dot.X = fixed.I(dot.X.Round())
		}
		face, ok := faces[key{rs.Font, rs.Size}]
		if !ok {
			face = rs.face()
			faces[key{rs.Font, rs.Size}] = face
		}
		if dr, mask, mp, _, ok := face.Glyph(dot, r); ok {
			draw.DrawMask(m, dr, image.Opaque, image.Point{}, mask, mp, draw.Over)
			if rs.FakeBold {
				draw.DrawMask(m, dr.Add(image.Pt(1, 0)), image.Opaque, image.Point{}, mask, mp, draw.Over)
			}
		}
	}
	return m, pos[len(pos)-1].Round()
}

package screen

import (
	"embed"
	"image"
	"image/draw"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// The font files come from public/fonts of the framework at v3.4.7. They are
// under the SIL Open Font License 1.1; see fonts/OFL.txt and fonts/README.md.
//
//go:embed fonts/*.ttf
var fontFiles embed.FS

// Font is an embedded typeface.
type Font struct {
	file string
	load func() *opentype.Font
}

func newFont(file string) *Font {
	return &Font{file, sync.OnceValue(func() *opentype.Font {
		b, err := fontFiles.ReadFile("fonts/" + file)
		if err != nil {
			panic(err)
		}
		f, err := opentype.Parse(b)
		if err != nil {
			panic(err)
		}
		return f
	})}
}

// The fonts of the TRMNL bundle. The TRMNL fonts are pixel fonts: use them
// at their design size (12, 16 or 21 px) for crisp glyphs. Inter is the
// variable font; this package draws its default instance (weight 400), as
// golang.org/x/image/font/opentype does not apply variation axes.
var (
	TRMNL12     = newFont("TRMNL12-Regular.ttf")
	TRMNL12Bold = newFont("TRMNL12-Bold.ttf")
	TRMNL16     = newFont("TRMNL16-Regular.ttf")
	TRMNL16Bold = newFont("TRMNL16-Bold.ttf")
	TRMNL21     = newFont("TRMNL21-Regular.ttf")
	TRMNL21Bold = newFont("TRMNL21-Bold.ttf")
	Inter       = newFont("Inter.ttf")
)

// Style is a font at a size in px with a CSS line-height in px.
type Style struct {
	Font       *Font
	Size       int
	LineHeight int
}

// The text styles of the og profile at 1 bit (TRMNL bundle).
var (
	TitleBarText = Style{TRMNL16Bold, 16, 16} // .title_bar .title and .instance
	TitleSmall   = Style{TRMNL16Bold, 16, 16} // .title--small
	TitleBase    = Style{TRMNL21, 21, 21}     // .title
	LabelBase    = Style{TRMNL16Bold, 16, 20} // .label
	LabelSmall   = Style{TRMNL12, 12, 12}     // .label--small, without its 1 px padding
	Description  = Style{TRMNL12, 12, 12}     // .description
	DescLarge    = Style{TRMNL16Bold, 16, 20} // .description--large
)

func (st Style) face() font.Face {
	f, err := opentype.NewFace(st.Font.load(), &opentype.FaceOptions{Size: float64(st.Size), DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	return f
}

// Width is the advance width of s in px.
func (st Style) Width(s string) int {
	pos := st.layout(s)
	return pos[len(pos)-1].Round()
}

// layout returns the pen position before each rune of s and after the last
// one, in 26.6 px from the start. It applies the font kerning (GPOS or kern
// table), as Chromium does by default. It does not use the kerning of
// opentype.Face: that one scales by the units per em, not by the size.
func (st Style) layout(s string) []fixed.Int26_6 {
	f := st.Font.load()
	var buf sfnt.Buffer
	ppem := fixed.I(st.Size)
	pos := []fixed.Int26_6{0}
	pen, prev := fixed.Int26_6(0), sfnt.GlyphIndex(0)
	for i, r := range []rune(s) {
		g, err := f.GlyphIndex(&buf, r)
		if err != nil {
			g = 0
		}
		if i > 0 {
			if k, err := f.Kern(&buf, prev, g, ppem, font.HintingNone); err == nil {
				pen += k
				pos[i] = pen
			}
		}
		a, err := f.GlyphAdvance(&buf, g, ppem, font.HintingNone)
		if err == nil {
			pen += a
		}
		pos = append(pos, pen)
		prev = g
	}
	return pos
}

// Baseline is the baseline offset from the top of the line box. Like Blink,
// it rounds ascent and descent to whole px and gives the line box the half
// leading (rounded down) above the ascent.
func (st Style) Baseline() int {
	m := st.face().Metrics()
	asc, desc := m.Ascent.Round(), m.Descent.Round()
	lead := st.LineHeight - asc - desc
	return asc + lead>>1 // the shift rounds down, also when lead is negative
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
	{1, 0}, {-1, 0}, {0, 1}, {0, -1}, // inner ring, radius 0.96
	{2, 0}, {-2, 0}, {0, 2}, {0, -2}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1}, // outer ring, radius 1.75
}

// paintMask paints the set pixels of m.
func (c *Canvas) paintMask(m *image.Alpha, ink bool) {
	for y := m.Rect.Min.Y; y < m.Rect.Max.Y; y++ {
		for x := m.Rect.Min.X; x < m.Rect.Max.X; x++ {
			if m.Pix[m.PixOffset(x, y)] != 0 {
				c.set(x, y, ink)
			}
		}
	}
}

// mask rasterizes s and returns a 1-bit mask (0 or 0xff) in canvas
// coordinates and the advance width.
//
// 1-bit rule: a pixel is ink when the glyph outline covers at least 50
// percent of it (alpha >= 128). Pixel fonts drawn at their design size on
// whole px have outlines on the pixel grid, so their coverage is 0 or 100
// percent and the rule changes nothing.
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

// raster draws the antialiased coverage of s (0 to 255) and returns it with
// the advance width.
func (st Style) raster(x, top int, s string) (*image.Alpha, int) {
	face := st.face()
	base := top + st.Baseline()
	pos := st.layout(s)
	w := pos[len(pos)-1].Ceil()
	pad := st.Size // room for side bearings, ascenders and descenders
	m := image.NewAlpha(image.Rect(x-pad, base-2*pad, x+w+pad, base+pad))
	for i, r := range []rune(s) {
		dot := fixed.Point26_6{X: fixed.I(x) + pos[i], Y: fixed.I(base)}
		if dr, mask, mp, _, ok := face.Glyph(dot, r); ok {
			draw.DrawMask(m, dr, image.Opaque, image.Point{}, mask, mp, draw.Over)
		}
	}
	return m, pos[len(pos)-1].Round()
}

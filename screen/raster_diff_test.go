package screen

import (
	"bytes"
	"image"
	"image/draw"
	"math/rand/v2"
	"slices"
	"testing"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

func (st Style) fontForOracle(buf *sfnt.Buffer, c []rune) (Style, bool) {
	for i := -1; i < len(st.Fallback); i++ {
		s := st
		if i >= 0 {
			s = st.Fallback[i]
		}
		if s.covers(buf, c) {
			return s, true
		}
	}
	return st, false
}

func (st Style) glyphStylesOracle(buf *sfnt.Buffer, rs []rune) []Style {
	out := make([]Style, len(rs))
	if len(st.Fallback) == 0 {
		for i, r := range rs {
			if !ignorable(r) {
				out[i] = st
			}
		}
		return out
	}
	for i := 0; i < len(rs); {
		j := i + 1
		for j < len(rs) && (unicode.Is(unicode.M, rs[j]) || ignorable(rs[j])) {
			j++
		}
		s, ok := st.fontForOracle(buf, rs[i:j])
		for k := i; k < j; k++ {
			switch {
			case ignorable(rs[k]):
			case ok:
				out[k] = s
			default:
				out[k], _ = st.fontForOracle(buf, rs[k:k+1])
			}
		}
		i = j
	}
	return out
}

func (st Style) layoutOracle(s string) ([]fixed.Int26_6, []Style) {
	var buf sfnt.Buffer
	rs := []rune(s)
	styles := st.glyphStylesOracle(&buf, rs)
	pos := make([]fixed.Int26_6, len(rs)+1)
	var pen fixed.Int26_6
	var last Style
	var prev sfnt.GlyphIndex
	for i, r := range rs {
		pos[i] = pen
		s := styles[i]
		if s.Font == nil {
			continue
		}
		f, ppem := s.Font.load(), fixed.I(s.Size)
		g, _ := f.GlyphIndex(&buf, r)
		if last.Font == s.Font && last.Size == s.Size {
			if k, err := f.Kern(&buf, prev, g, ppem, font.HintingNone); err == nil {
				pen += k
				pos[i] = pen
			}
		}
		if a, err := f.GlyphAdvance(&buf, g, ppem, font.HintingNone); err == nil {
			pen += a
		}
		last, prev = s, g
	}
	pos[len(rs)] = pen
	return pos, styles
}

func (st Style) rasterOracle(x, top int, s string) (*image.Alpha, int) {
	base := top + st.Baseline()
	pos, styles := st.layoutOracle(s)
	w := pos[len(pos)-1].Ceil()
	pad := st.Size
	for _, rs := range styles {
		pad = max(pad, rs.Size)
	}
	m := image.NewAlpha(image.Rect(x-pad, base-2*pad, x+w+pad, base+pad))
	type key struct {
		f    *Font
		size int
	}
	faces := map[key]font.Face{}
	for i, r := range []rune(s) {
		rs := styles[i]
		if rs.Font == nil {
			continue
		}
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

var diffAlphabet = []rune("abcXYZ019 ,.!%(é́\u200d\u00adЖжΩ漢あ→€\U0001F600")

func randString(r *rand.Rand) string {
	rs := make([]rune, r.IntN(40))
	for i := range rs {
		rs[i] = diffAlphabet[r.IntN(len(diffAlphabet))]
	}
	return string(rs)
}

func TestRasterMatchesOracle(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	styles := []Style{
		Description, TitleBase, LabelBase,
		{Font: TRMNL16, Size: 16, LineHeight: 20, Fallback: []Style{{Font: Inter, Size: 16}, {Font: TRMNL12, Size: 12}}, FakeBold: true},
		{Font: Inter, Size: 13, LineHeight: 16, Fallback: []Style{{Font: TRMNL21, Size: 21}}},
	}
	for i := range 400 {
		st, s := styles[i%len(styles)], randString(r)
		x, top := r.IntN(100), r.IntN(100)
		a, wa := st.raster(x, top, s)
		b, wb := st.rasterOracle(x, top, s)
		pa, _ := st.layout(s)
		pb, _ := st.layoutOracle(s)
		sameRaster := slices.Equal(pa, pb) && wa == wb && a.Rect == b.Rect && bytes.Equal(a.Pix, b.Pix)
		if !sameRaster {
			t.Fatalf("case %d: raster of %q differs from the oracle", i, s)
		}
	}
}

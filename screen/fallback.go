package screen

import (
	"bytes"
	"errors"
	"fmt"
	"unicode"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// NewFont parses a font file that holds one font: TTF or OTF (TrueType or
// CFF outlines). Use NewFonts for a TTC or OTC collection. Text paints
// without antialiasing, so a pixel font stays crisp at its design size or at
// an integer multiple of it.
func NewFont(data []byte) (*Font, error) {
	fs, err := NewFonts(data)
	if err != nil {
		return nil, err
	}
	if len(fs) != 1 {
		return nil, fmt.Errorf("screen: a collection of %d fonts: use NewFonts", len(fs))
	}
	return fs[0], nil
}

// NewFonts parses a TTF, OTF, TTC or OTC file and gives its fonts in file
// order. It refuses a WOFF or WOFF2 file and a font with no glyph outlines,
// such as a colour bitmap emoji font, because Text cannot draw them.
//
// The data can come from a source that you do not trust: a bad font gives an
// error, not a panic. A TrueType glyph that needs too much memory gives an
// error too. NewFonts does not run each glyph of a CFF font: Text runs them,
// and does not draw such a glyph.
func NewFonts(data []byte) (fs []*Font, err error) {
	defer func() {
		if r := recover(); r != nil {
			fs, err = nil, fmt.Errorf("screen: a font that does not parse: %v", r)
		}
	}()
	if bytes.HasPrefix(data, []byte("wOF")) {
		return nil, errors.New("screen: a WOFF or WOFF2 file: decompress it to TTF or OTF")
	}
	if bytes.HasPrefix(data, []byte{0, 0, 1, 0}) {
		return nil, errors.New("screen: a dfont file: convert it to TTF or OTF")
	}
	c, err := opentype.ParseCollection(data)
	if err != nil {
		return nil, fmt.Errorf("screen: %w", err)
	}
	fs = make([]*Font, c.NumFonts())
	p := fontParser{c, data, maxCopies + 4*int64(len(data)), map[cffTables]*cffMeter{}}
	for i := range fs {
		f, err := p.font(i)
		if err != nil {
			return nil, fmt.Errorf("screen: font %d: %w", i, err)
		}
		fs[i] = f
	}
	return fs, nil
}

type fontParser struct {
	c      *opentype.Collection
	data   []byte
	left   int64
	meters map[cffTables]*cffMeter
}

// font parses font i. It fails for a font with no glyph outlines, with a glyph above the limits, or
// with more than left bytes of table copies and glyph loads, and lowers left.
func (p *fontParser) font(i int) (*Font, error) {
	// Step 1: check the copies and the glyphs, because the parser can load some glyphs.
	t, err := readTables(p.data, i)
	if err != nil {
		return nil, err
	}
	if p.left -= t.copies(p.left); p.left < 0 {
		return nil, errCopies
	}
	var outline bool
	var meter *cffMeter
	var most int64
	if t.cff {
		if meter, err = p.meter(t); err == nil {
			outline, most = meter.outline, meter.most
		}
	} else {
		w := t.glyphs()
		if outline, err = w.check(); err == nil {
			p.left -= partSize * w.parts
			most = w.most
		}
	}
	if err != nil {
		return nil, err
	}
	if t.loadsGlyphs() {
		p.left -= loadSize * most
	}
	if p.left < 0 {
		return nil, errCopies
	}
	// Step 2: parse the font.
	f, err := p.c.Font(i)
	if err != nil {
		return nil, err
	}
	if !outline {
		return nil, errors.New("no glyph outlines (a bitmap font)")
	}
	return &Font{parsed: f, caller: true, meter: meter}, nil
}

// Has reports whether Text can draw r: Font or a fallback has a glyph for
// it, or r is a default ignorable code point (such as ZWJ, a variation
// selector or a soft hyphen), which Text draws with no width and no ink.
func (st Style) Has(r rune) bool {
	var buf sfnt.Buffer
	_, ok := st.fontFor(&buf, []rune{r})
	return ok
}

// pick gives the style of an index from glyphStyles: 1 is st, and 2 and above
// are st.Fallback[i-2]. Index 0 has no style.
func (st *Style) pick(i uint8) *Style {
	if i <= 1 {
		return st
	}
	return &st.Fallback[i-2]
}

// fontFor gives the index (see pick) of the first of st and its fallbacks that
// has a glyph for each rune of c that is not ignorable, and true. With no such
// style it gives 1 (st) and false.
func (st Style) fontFor(buf *sfnt.Buffer, c []rune) (uint8, bool) {
	for i := range uint8(len(st.Fallback) + 1) {
		if st.pick(i+1).covers(buf, c) {
			return i + 1, true
		}
	}
	return 1, false
}

// covers reports whether the font of st has a glyph for each rune of c.
// Ignorable runes do not count.
func (st Style) covers(buf *sfnt.Buffer, c []rune) bool {
	f := st.Font.load()
	for _, r := range c {
		g, err := f.GlyphIndex(buf, r)
		missingGlyph := !ignorable(r) && (err != nil || g == 0)
		if missingGlyph {
			return false
		}
	}
	return true
}

// glyphStyles gives the style index (see pick) that draws each rune of rs, 0
// for an ignorable rune. A base rune and the marks after it share the first
// style that has them all; with none, each rune takes its own.
func (st Style) glyphStyles(buf *sfnt.Buffer, rs []rune) []uint8 {
	out := make([]uint8, len(rs))
	if len(st.Fallback) == 0 {
		return st.ownStyles(out, rs)
	}
	for i := 0; i < len(rs); {
		j := i + 1
		for j < len(rs) && (unicode.Is(unicode.M, rs[j]) || ignorable(rs[j])) {
			j++
		}
		s, ok := st.fontFor(buf, rs[i:j])
		for k := i; k < j; k++ {
			switch {
			case ignorable(rs[k]):
			case ok:
				out[k] = s
			default:
				out[k], _ = st.fontFor(buf, rs[k:k+1])
			}
		}
		i = j
	}
	return out
}

// ownStyles fills out for a style with no fallback: each rune that is not
// ignorable takes st, so no glyph lookup is needed.
func (st Style) ownStyles(out []uint8, rs []rune) []uint8 {
	for i, r := range rs {
		if !ignorable(r) {
			out[i] = 1
		}
	}
	return out
}

// ignorable reports whether r has the Unicode property
// Default_Ignorable_Code_Point, derived as in DerivedCoreProperties.txt.
func ignorable(r rune) bool {
	switch {
	case unicode.In(r, unicode.White_Space, unicode.Prepended_Concatenation_Mark),
		0xFFF9 <= r && r <= 0xFFFB, 0x13430 <= r && r <= 0x13440:
		return false
	}
	return unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Cf, unicode.Variation_Selector)
}

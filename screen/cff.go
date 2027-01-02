package screen

import (
	"encoding/binary"
	"errors"
	"io"
	"sync"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

const maxGlyphBytes = 1 << 18

var errReads = errors.New("a CFF table or glyph reads too many bytes")

type cffMeter struct {
	mu      sync.Mutex
	font    *opentype.Font
	header  []byte
	data    []byte
	left    int64
	outline bool
	most    int64
}

type cffTables struct{ cff, cmap tableRange }

// meter gives the checked meter of a CFF font. Fonts of one file with the same glyphs share it. The
// parser of x/image uses the cmap table to load glyphs only for an OS/2 version below 2.
func (p *fontParser) meter(t fontTables) (*cffMeter, error) {
	key := cffTables{cff: t.at["CFF "]}
	if t.loadsGlyphs() {
		key.cmap = t.at["cmap"]
	}
	if m := p.meters[key]; m != nil {
		return m, nil
	}
	m, err := newCFFMeter(t, key.cmap, p.left)
	if err != nil {
		return nil, err
	}
	p.left, p.meters[key] = m.left, m
	return m, m.check()
}

// newCFFMeter parses the glyph tables of t again through a reader that stops after left bytes. Its
// OS/2 table has version 2, so that the parser loads no glyph. It has no characters for an empty cmap.
func newCFFMeter(t fontTables, cmap tableRange, left int64) (*cffMeter, error) {
	be, tags := binary.BigEndian, []string{"CFF ", "OS/2", "cmap", "head", "hhea", "hmtx", "maxp", "post"}
	dirSize := 12 + 16*len(tags)
	os2 := append([]byte{0, 2}, make([]byte, 94)...)
	noChars := []byte{0, 0, 0, 1, 0, 3, 0, 1, 0, 0, 0, 12, 0, 6, 0, 10, 0, 0, 0, 0, 0, 0, 0, 0}
	h := append(be.AppendUint16([]byte("OTTO"), uint16(len(tags))), make([]byte, 6)...)
	for _, tag := range tags {
		r := t.at[tag]
		r.start += dirSize + len(os2) + len(noChars)
		switch {
		case tag == "OS/2":
			r = tableRange{dirSize, len(os2)}
		case tag == "cmap" && cmap.size == 0:
			r = tableRange{dirSize + len(os2), len(noChars)}
		}
		h = append(append(h, tag...), 0, 0, 0, 0)
		h = be.AppendUint32(be.AppendUint32(h, uint32(r.start)), uint32(r.size))
	}
	m := &cffMeter{header: append(append(h, os2...), noChars...), data: t.data, left: left}
	var err error
	m.font, err = opentype.ParseReaderAt(m)
	return m, err
}

// ReadAt reads from the header and the font data after it.
func (m *cffMeter) ReadAt(p []byte, off int64) (int, error) {
	if m.left -= int64(len(p)); m.left < 0 {
		return 0, errReads
	}
	src := m.header
	if n := int64(len(src)); off >= n {
		src, off = m.data, off-n
	}
	n := copy(p, src[min(off, int64(len(src))):])
	if n < len(p) {
		return n, io.ErrUnexpectedEOF
	}
	return n, nil
}

// check fails when a glyph that the parser of x/image can load reads too many bytes, and sets
// outline when a glyph has an outline, and most to the bytes that the larger one of them reads.
func (m *cffMeter) check() error {
	var buf sfnt.Buffer
	for _, r := range "xH" {
		m.left = maxGlyphBytes
		g, _ := m.font.GlyphIndex(&buf, r)
		if _, err := m.font.LoadGlyph(&buf, g, fixed.I(16), nil); errors.Is(err, errReads) {
			return err
		}
		m.most = max(m.most, maxGlyphBytes-m.left)
	}
	m.left = maxGlyphBytes
	for g := 0; g < m.font.NumGlyphs() && !m.outline; g++ {
		segs, err := m.font.LoadGlyph(&buf, sfnt.GlyphIndex(g), fixed.I(16), nil)
		if errors.Is(err, errReads) {
			return err
		}
		m.outline = err == nil && len(segs) > 0
	}
	return nil
}

// LoadGlyph is sfnt.Font.LoadGlyph with an error for a glyph that reads more than maxGlyphBytes.
func (m *cffMeter) LoadGlyph(buf *sfnt.Buffer, g sfnt.GlyphIndex, ppem fixed.Int26_6, opts *sfnt.LoadGlyphOptions) (sfnt.Segments, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.left = maxGlyphBytes
	return m.font.LoadGlyph(buf, g, ppem, opts)
}

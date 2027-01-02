package screen

import (
	"encoding/binary"
	"errors"
)

const (
	maxGlyphCost  = 1 << 16
	maxGlyphDepth = 7
	maxGlyphParts = 64
	partSize      = 8
	loadSize      = 16
)

var (
	errGlyphCost  = errors.New("a compound glyph expands to more than 65536 points and parts")
	errGlyphDepth = errors.New("a compound glyph nests deeper than 7 levels")
)

type glyfWalk struct {
	glyphs [][]byte
	cost   []int
	levels []int
	parts  int64
	most   int64
	ink    bool
}

// glyphs gives the glyph data of a TrueType font at the places where x/image reads it: a long loca
// offset wraps in 32 bits. It gives no glyphs for tables that x/image refuses.
func (t fontTables) glyphs() *glyfWalk {
	be, w := binary.BigEndian, &glyfWalk{}
	head, maxp, loca := t.table("head"), t.table("maxp"), t.table("loca")
	if len(head) != 54 || len(maxp) != 32 {
		return w
	}
	n, start := int(be.Uint16(maxp[4:])), uint32(t.at["glyf"].start)
	at, entry := func(g int) uint32 { return start + 2*uint32(be.Uint16(loca[2*g:])) }, 2
	if be.Uint16(head[50:]) != 0 {
		at, entry = func(g int) uint32 { return start + be.Uint32(loca[4*g:]) }, 4
	}
	if len(loca) != entry*(n+1) {
		return w
	}
	w.glyphs, w.cost, w.levels = make([][]byte, n), make([]int, n), make([]int, n)
	for g := range w.glyphs {
		from, to := at(g), at(g+1)
		inFile := from <= to && uint64(to) <= uint64(len(t.data))
		if inFile {
			w.glyphs[g] = t.data[from:to]
		}
	}
	return w
}

// check fails when a glyph of the font expands above the limits, and reports whether a glyph has
// points. It sets most to the cost of the largest glyph.
func (w *glyfWalk) check() (bool, error) {
	for g := range w.glyphs {
		n, err := w.expand(g, 0)
		if err != nil {
			return false, err
		}
		w.most = max(w.most, int64(n))
	}
	return w.ink, nil
}

// expand gives the points plus component loads of glyph g at depth.
func (w *glyfWalk) expand(g, depth int) (int, error) {
	if depth > maxGlyphDepth {
		return 0, errGlyphDepth
	}
	if g >= len(w.glyphs) || len(w.glyphs[g]) < 10 {
		return 0, nil
	}
	if c := w.cost[g]; c > 0 {
		if depth+w.levels[g] > maxGlyphDepth {
			return 0, errGlyphDepth
		}
		return c - 1, nil
	}
	d := w.glyphs[g]
	contours := int(int16(binary.BigEndian.Uint16(d)))
	var n int
	var err error
	switch {
	case contours < 0:
		n, err = w.components(g, depth)
	case contours > 0 && len(d) >= 10+2*contours:
		n = 1 + int(binary.BigEndian.Uint16(d[8+2*contours:]))
		w.ink = true
	}
	if err != nil {
		return 0, err
	}
	w.cost[g] = n + 1
	return n, nil
}

// components gives the cost of the parts of compound glyph g at depth, and
// keeps in levels how deep they nest. The cost is 0 above maxGlyphParts,
// because x/image then loads none of the parts.
func (w *glyfWalk) components(g, depth int) (int, error) {
	const words, scale, more, xyScale, twoByTwo = 1 << 0, 1 << 3, 1 << 5, 1 << 6, 1 << 7
	d, total, flags := w.glyphs[g][10:], 0, uint16(more)
	for parts := 0; flags&more != 0 && len(d) >= 4; parts++ {
		if parts == maxGlyphParts {
			return 0, nil
		}
		w.parts++
		flags = binary.BigEndian.Uint16(d)
		part := int(binary.BigEndian.Uint16(d[2:]))
		n, err := w.expand(part, depth+1)
		if err != nil {
			return 0, err
		}
		if part < len(w.levels) {
			w.levels[g] = max(w.levels[g], 1+w.levels[part])
		}
		if total += 1 + n; total > maxGlyphCost {
			return 0, errGlyphCost
		}
		size := 6
		if flags&words != 0 {
			size = 8
		}
		switch {
		case flags&scale != 0:
			size += 2
		case flags&xyScale != 0:
			size += 4
		case flags&twoByTwo != 0:
			size += 8
		}
		d = d[min(size, len(d)):]
	}
	return total, nil
}

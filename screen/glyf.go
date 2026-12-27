package screen

import (
	"encoding/binary"
	"fmt"
)

const (
	maxGlyphCost  = 1 << 16
	maxGlyphDepth = 7
)

var (
	errGlyphCost  = fmt.Errorf("a compound glyph expands to more than %d points and parts", maxGlyphCost)
	errGlyphDepth = fmt.Errorf("a compound glyph nests deeper than %d levels", maxGlyphDepth)
)

type glyfWalk struct {
	glyphs [][]byte
	cost   []int
	levels []int
	ink    bool
}

// trueType gives the glyph data of font i of data, and false for a CFF font (version "OTTO").
// data must have passed opentype.ParseCollection and Font, which check the tables.
func trueType(data []byte, i int) (*glyfWalk, bool) {
	be := binary.BigEndian
	off := 0
	if string(data[:4]) == "ttcf" {
		off = int(be.Uint32(data[12+4*i:]))
	}
	if string(data[off:off+4]) == "OTTO" {
		return nil, false
	}
	tables, starts := map[string][]byte{}, map[string]int64{}
	for t := range int(be.Uint16(data[off+4:])) {
		e := data[off+12+16*t:]
		tag, at, n := string(e[:4]), int64(be.Uint32(e[8:])), int64(be.Uint32(e[12:]))
		tables[tag], starts[tag] = data[at:at+n], at
	}
	w := &glyfWalk{}
	loca := tables["loca"]
	if len(loca) == 0 {
		return w, true
	}
	long := be.Uint16(tables["head"][50:]) != 0
	at := func(g int) int64 {
		if long {
			return starts["glyf"] + int64(be.Uint32(loca[4*g:]))
		}
		return starts["glyf"] + 2*int64(be.Uint16(loca[2*g:]))
	}
	w.glyphs = make([][]byte, be.Uint16(tables["maxp"][4:]))
	for g := range w.glyphs {
		from, to := at(g), at(g+1)
		inFile := from <= to && to <= int64(len(data))
		if inFile {
			w.glyphs[g] = data[from:to]
		}
	}
	w.cost, w.levels = make([]int, len(w.glyphs)), make([]int, len(w.glyphs))
	return w, true
}

// check fails when a glyph of the font expands above the limits, and reports whether a glyph has
// points.
func (w *glyfWalk) check() (bool, error) {
	for g := range w.glyphs {
		if _, err := w.expand(g, 0); err != nil {
			return false, err
		}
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
// keeps in levels how deep they nest.
func (w *glyfWalk) components(g, depth int) (int, error) {
	const words, scale, more, xyScale, twoByTwo = 1 << 0, 1 << 3, 1 << 5, 1 << 6, 1 << 7
	d, total, flags := w.glyphs[g][10:], 0, uint16(more)
	for flags&more != 0 && len(d) >= 4 {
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

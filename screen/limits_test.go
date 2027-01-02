package screen

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// sfntTables reads the table directory of a single sfnt font.
func sfntTables(d []byte) map[string][]byte {
	be := binary.BigEndian
	m := map[string][]byte{}
	for i := range int(be.Uint16(d[4:])) {
		e := d[12+16*i:]
		off, n := be.Uint32(e[8:]), be.Uint32(e[12:])
		m[string(e[:4])] = append([]byte(nil), d[off:off+n]...)
	}
	return m
}

// sfntBuild writes a font of the kind of d with the tables m.
func sfntBuild(d []byte, m map[string][]byte) []byte {
	be := binary.BigEndian
	tags := slices.Sorted(maps.Keys(m))
	out := append(be.AppendUint16(bytes.Clone(d[:4]), uint16(len(tags))), make([]byte, 6+16*len(tags))...)
	for i, tag := range tags {
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		e := out[12+16*i:]
		copy(e, tag)
		be.PutUint32(e[8:], uint32(len(out)))
		be.PutUint32(e[12:], uint32(len(m[tag])))
		out = append(out, m[tag]...)
	}
	return out
}

// tableAt gives the offset of a table of the single font d.
func tableAt(d []byte, tag string) uint32 {
	for e := d[12:]; ; e = e[16:] {
		if string(e[:4]) == tag {
			return binary.BigEndian.Uint32(e[8:])
		}
	}
}

// u16s gives vs as 16-bit big-endian numbers.
func u16s(vs ...int) []byte {
	var b []byte
	for _, v := range vs {
		b = binary.BigEndian.AppendUint16(b, uint16(v))
	}
	return b
}

// oldOS2 gives d with an OS/2 table of version 0, for which x/image loads the glyph of 'x', and with
// 'x' as glyph g.
func oldOS2(d []byte, g int) []byte {
	m := sfntTables(d)
	m["OS/2"] = make([]byte, 78)
	m["cmap"] = u16s(0, 1, 3, 1, 0, 12, 6, 12, 0, 'x', 1, g)
	return sfntBuild(d, m)
}

// wrapLoca gives d with its glyphs before the glyf table. Each loca offset is then above 2^31, and
// the sum with the start of glyf wraps in 32 bits.
func wrapLoca(d []byte) []byte {
	be := binary.BigEndian
	m := sfntTables(d)
	old := (len(m["OS/2"]) + 3) &^ 3
	m["OS/2"] = append(append(m["OS/2"], make([]byte, old-len(m["OS/2"]))...), m["glyf"]...)
	m["glyf"] = nil
	d = sfntBuild(d, m)
	for loca := d[tableAt(d, "loca"):][:len(m["loca"])]; len(loca) > 0; loca = loca[4:] {
		be.PutUint32(loca, be.Uint32(loca)+tableAt(d, "OS/2")+uint32(old)-tableAt(d, "glyf"))
	}
	return d
}

// compoundFont gives a font in which each glyph below depth holds fan copies of the next one. The
// last glyph has points on-curve points, or no data for 0.
func compoundFont(t testing.TB, fan, depth, points int) []byte {
	be := binary.BigEndian
	d := loadFixture(t, "fixture.ttf")
	m := sfntTables(d)
	var glyf, loca, hmtx []byte
	mark := func() { loca = be.AppendUint32(loca, uint32(len(glyf))) }
	mark()
	for k := range depth {
		glyf = append(glyf, 0xff, 0xff, 0, 0, 0, 0, 0, 0, 0, 0)
		for i := range fan {
			flags := uint16(0x0002)
			if i < fan-1 {
				flags |= 0x0020
			}
			glyf = be.AppendUint16(be.AppendUint16(glyf, flags), uint16(k+1))
			glyf = append(glyf, 0, 0)
		}
		mark()
	}
	if points > 0 {
		glyf = append(glyf, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0)
		glyf = be.AppendUint16(be.AppendUint16(glyf, uint16(points-1)), 0)
		for left := points; left > 0; left -= 256 {
			glyf = append(glyf, 0x39, byte(min(left, 256)-1))
		}
		glyf = append(glyf, make([]byte, len(glyf)%2)...)
	}
	mark()
	for range depth + 1 {
		hmtx = be.AppendUint32(hmtx, 600<<16)
	}
	m["glyf"], m["loca"], m["hmtx"] = glyf, loca, hmtx
	be.PutUint16(m["head"][50:], 1)
	be.PutUint16(m["maxp"][4:], uint16(depth+1))
	be.PutUint16(m["hhea"][34:], uint16(depth+1))
	m["post"] = append([]byte{0, 3, 0, 0}, make([]byte, 28)...)
	return sfntBuild(d, m)
}

// allocated gives the bytes that f allocates.
func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// TestNewFontsBoundsCompoundGlyphs checks small fonts whose glyphs expand far above their size.
func TestNewFontsBoundsCompoundGlyphs(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
		want string
	}{
		{"many points", compoundFont(t, 4, 1, 65535), "expands"},
		{"many loads", compoundFont(t, 9, 7, 0), "expands"},
		{"deep", compoundFont(t, 1, 20, 3), "nests"},
		{"many points with an old OS/2 table", oldOS2(compoundFont(t, 4, 2, 65535), 1), "expands"},
		{"many points at offsets that wrap", wrapLoca(compoundFont(t, 4, 2, 65535)), "expands"},
		{"deep at offsets that wrap", wrapLoca(compoundFont(t, 1, 20, 3)), "nests"},
	} {
		data := c.data
		var err error
		n := allocated(func() { _, err = NewFonts(data) })
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %d byte font: error %v, want %q", c.name, len(data), err, c.want)
		}
		if n > 4<<20 {
			t.Errorf("%s: %d bytes allocated", c.name, n)
		}
	}
	small := compoundFont(t, 4, 3, 100)
	for name, data := range map[string][]byte{"": small, " with an old OS/2 table": oldOS2(small, 1), " at offsets that wrap": wrapLoca(small)} {
		if _, err := NewFonts(data); err != nil {
			t.Errorf("a small compound font%s: %v", name, err)
		}
	}
}

// TestTextBoundsGlyphSize checks a font with 1 unit per em, so each glyph is thousands of em.
func TestTextBoundsGlyphSize(t *testing.T) {
	d := loadFixture(t, "fixture.ttf")
	m := sfntTables(d)
	binary.BigEndian.PutUint16(m["head"][18:], 1)
	f, err := NewFont(sfntBuild(d, m))
	if err != nil {
		t.Fatal(err)
	}
	st := Style{Font: f, Size: 10, LineHeight: 10}
	c := New(false)
	var w int
	n := allocated(func() { w = c.Text(0, 0, st, "中") })
	if w > 16*st.Size || n > 1<<20 {
		t.Errorf("one rune: width %d, %d bytes allocated", w, n)
	}
}

// FuzzNewFonts checks that a font gives an error or draws text, with no panic and with little memory.
func FuzzNewFonts(f *testing.F) {
	for _, name := range []string{"fixture.ttf", "fixture.otf", "fixture.ttc", "blank.ttf"} {
		f.Add(loadFixture(f, name))
	}
	d := loadFixture(f, "fixture.ttf")
	bomb := compoundFont(f, 4, 2, 65535)
	for _, data := range [][]byte{
		bomb, oldOS2(bomb, 1), wrapLoca(bomb), wrapLoca(compoundFont(f, 4, 3, 100)), compoundFont(f, maxGlyphParts+1, 1, 1010),
		kernFont(d, 1, 0, 1, cutPairs()), kernFont(d, 0, 1, 1, cutPairs()), kernFont(d, 0, 0, 1, cutPairs()),
		kernFont(d, 0, 0, 1, classPairs(200)), kernFont(d, 0, 0, 1, wrapClasses()), sharedParts(f, 100), kernFont(d, 0, 0, 4000, classPairs(10000)),
		callFont(f, 'x', 12, 6), callFont(f, 'A', 12, 6), callFont(f, 'A', 2, 1),
		collection(oldOS2(compoundFont(f, 2, 1, maxGlyphCost/2-1), 1), 256), collection(callFontOldOS2(f, 12, 3), 256),
	} {
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		n := allocated(func() {
			fs, _ := NewFonts(data)
			for _, font := range fs[:min(len(fs), 2)] {
				st := Style{Font: font, Size: 12, LineHeight: 12}
				st.Has(0x1F600)
				st.Width("AxA中A")
				New(false).Text(0, 0, st, "AH中")
			}
		})
		if n > uint64(256<<20+64*len(data)) {
			t.Errorf("%d byte file: %d bytes allocated", len(data), n)
		}
	})
}

// glyphFont gives the fixture font with the glyphs gs and a long loca table.
func glyphFont(t testing.TB, gs ...[]byte) []byte {
	be := binary.BigEndian
	d := loadFixture(t, "fixture.ttf")
	m := sfntTables(d)
	var glyf, loca, hmtx []byte
	for _, g := range gs {
		loca = be.AppendUint32(loca, uint32(len(glyf)))
		glyf, hmtx = append(glyf, g...), be.AppendUint32(hmtx, 600<<16)
	}
	m["glyf"], m["loca"], m["hmtx"] = glyf, be.AppendUint32(loca, uint32(len(glyf))), hmtx
	be.PutUint16(m["head"][50:], 1)
	be.PutUint16(m["maxp"][4:], uint16(len(gs)))
	be.PutUint16(m["hhea"][34:], uint16(len(gs)))
	m["post"] = append([]byte{0, 3, 0, 0}, make([]byte, 28)...)
	return sfntBuild(d, m)
}

// TestNewFontsGlyphEdges checks fonts at the glyph limits and odd glyph records.
func TestNewFontsGlyphEdges(t *testing.T) {
	simple := func(contours int16, tail ...byte) []byte {
		return append(binary.BigEndian.AppendUint16(nil, uint16(contours)), append(make([]byte, 8), tail...)...)
	}
	leaf := simple(1, 0, 2, 0, 0, 0x39, 2)
	part := func(g byte) []byte { return append(simple(-1), 0, 2, 0, g, 0, 0) }
	scaled := func(flag byte, n int) []byte {
		g := append(append(simple(-1), 0, 0x20|flag, 0, 1, 0, 0), make([]byte, n)...)
		return append(g, 0, 0, 0, 2, 0, 0)
	}
	withLoca := func(d []byte, offs ...uint32) []byte {
		m := sfntTables(d)
		m["loca"] = nil
		for _, o := range offs {
			m["loca"] = binary.BigEndian.AppendUint32(m["loca"], o)
		}
		return sfntBuild(d, m)
	}
	one := glyphFont(t, leaf)
	for _, c := range []struct {
		name string
		data []byte
		want string
	}{
		{"depth at the limit", compoundFont(t, 1, maxGlyphDepth, 3), ""},
		{"depth above the limit", compoundFont(t, 1, maxGlyphDepth+1, 3), fmt.Sprintf("deeper than %d levels", maxGlyphDepth)},
		{"cost at the limit", compoundFont(t, 2, 1, maxGlyphCost/2-1), ""},
		{"cost above the limit", compoundFont(t, 2, 1, maxGlyphCost/2), fmt.Sprintf("more than %d points", maxGlyphCost)},
		{"parts at the limit", compoundFont(t, maxGlyphParts, 1, 1100), "expands"},
		{"more parts than x/image loads", compoundFont(t, maxGlyphParts+1, 1, 1010), ""},
		{"a part past the last glyph", glyphFont(t, part(2), leaf), ""},
		{"only an empty glyph", glyphFont(t, simple(0, 0, 0)), "no glyph outlines"},
		{"an empty glyph with instructions", glyphFont(t, simple(0, append([]byte{0, 32}, make([]byte, 32)...)...), leaf), ""},
		{"a cut glyph of 65536 points", glyphFont(t, part(1), simple(1, 0xFF, 0xFF), leaf), "expands"},
		{"a cut part of 4 bytes", glyphFont(t, append(simple(-1), 0, 0, 0, 2), leaf, simple(1, 0xFF, 0xFF)), "expands"},
		{"a cut header", glyphFont(t, simple(1), leaf), ""},
		{"two contours, cut", glyphFont(t, simple(2, 0, 0), leaf), ""},
		{"a scaled part", glyphFont(t, scaled(0x08, 2), leaf, simple(1, 0xFF, 0xFF)), "expands"},
		{"a part scaled in x and y", glyphFont(t, scaled(0x40, 4), leaf, simple(1, 0xFF, 0xFF)), "expands"},
		{"a part with a 2x2 transform", glyphFont(t, scaled(0x80, 8), leaf, simple(1, 0xFF, 0xFF)), "expands"},
		{"a glyph that ends before it starts", withLoca(glyphFont(t, leaf, leaf), 0, 16, 8), ""},
		{"a glyph that ends at the end of the file", withLoca(one, 0, uint32(len(one))-tableAt(one, "glyf")), ""},
	} {
		_, err := NewFonts(c.data)
		wrongResult := (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want)
		if wrongResult {
			t.Errorf("%s: error %v, want %q", c.name, err, c.want)
		}
	}
}

// kernFont gives d with a GPOS table that has one feature and one lookup. The feature list uses
// lookup index lookup uses times, and sub is the pair table.
func kernFont(d []byte, feature, lookup, uses int, sub []byte) []byte {
	script := append(append(u16s(1), "latn"...), u16s(8, 4, 0, 0, 0xffff, 1, feature)...)
	lookups := append(u16s(1, 4, 2, 0, 1, 8), sub...)
	features := append(append(u16s(1), "kern"...), u16s(8, 0, uses)...)
	for range uses {
		features = append(features, u16s(lookup)...)
	}
	m := sfntTables(d)
	m["GPOS"] = slices.Concat(u16s(1, 0, 10, 10+len(script)+len(lookups), 10+len(script)), script, lookups, features)
	return sfntBuild(d, m)
}

// cutPairs gives a pair table that covers all glyphs, with offsets into its own header, so that
// x/image reads past its copy of the table.
func cutPairs() []byte {
	const pairs = 100
	b := u16s(1, 10+2*pairs, 4, 0, pairs)
	for range pairs {
		b = append(b, 0, 10)
	}
	return append(b, u16s(2, 1, 0, 0xFFFF, pairs/2)...)
}

// TestBadKernTables checks fonts whose GPOS table makes x/image panic.
func TestBadKernTables(t *testing.T) {
	d := loadFixture(t, "fixture.ttf")
	if _, err := NewFonts(kernFont(d, 0, 0, 1, cutPairs())); err != nil {
		t.Errorf("good indexes: %v", err)
	}
	for name, data := range map[string][]byte{
		"feature index": kernFont(d, 1, 0, 1, cutPairs()),
		"lookup index":  kernFont(d, 0, 1, 1, cutPairs()),
	} {
		if _, err := NewFonts(data); err == nil || !strings.Contains(err.Error(), "does not parse") {
			t.Errorf("%s: error %v", name, err)
		}
	}
	good, err := NewFont(d)
	if err != nil {
		t.Fatal(err)
	}
	bad, err := NewFont(kernFont(d, 0, 0, 1, cutPairs()))
	if err != nil {
		t.Fatal(err)
	}
	const text = "AA中中A"
	if got, want := (Style{Font: bad, Size: 10}).Width(text), (Style{Font: good, Size: 10}).Width(text); got != want {
		t.Errorf("a bad pair table: width %d, want %d with no kerning", got, want)
	}
}

// classPairs gives a pair table with a class list of n glyphs, which x/image copies at each use.
func classPairs(n int) []byte {
	return append(u16s(2, 18, 4, 0, 22, 18, 1, 1, 0, 1, 0, 1, 0, n), make([]byte, 2*n)...)
}

// wrapClasses gives a pair table with 49,152 times 43,691 classes: the size of the values is 32,768
// bytes in 32 bits.
func wrapClasses() []byte {
	b := u16s(2, 16, 4, 0, 26, 36, 49152, 43691, 2, 1, 0, 0xFFFF, 0, 2, 1, 0, 0xFFFF, 30000, 2, 1, 0, 0xFFFF, 30000)
	return append(b, make([]byte, 33000)...)
}

// collection gives a TTC file of n fonts that all are the font d.
func collection(d []byte, n int) []byte {
	be := binary.BigEndian
	start := uint32(12 + 4*n)
	out := be.AppendUint32([]byte("ttcf\x00\x01\x00\x00"), uint32(n))
	for range n {
		out = be.AppendUint32(out, start)
	}
	out = append(out, d...)
	for i := range int(be.Uint16(d[4:])) {
		at := out[int(start)+12+16*i+8:]
		be.PutUint32(at, be.Uint32(at)+start)
	}
	return out
}

// sharedParts gives a font of n glyphs that have the same list of 64 parts, and one glyph with points.
func sharedParts(t testing.TB, n int) []byte {
	gs := make([][]byte, n+1)
	gs[n] = []byte{0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0x39, 2}
	gs[0] = append([]byte{0xFF, 0xFF}, make([]byte, 8)...)
	for i := range maxGlyphParts {
		flags := 0x22
		if i == maxGlyphParts-1 {
			flags = 2
		}
		gs[0] = append(gs[0], u16s(flags, 0xFFFF, 0)...)
	}
	d := glyphFont(t, gs...)
	for i, loca := 0, d[tableAt(d, "loca"):]; i < n; i++ {
		binary.BigEndian.PutUint32(loca[4*i:], uint32(i%2*len(gs[0])))
	}
	return d
}

// TestNewFontsBoundsTableCopies checks small files that make x/image copy the same table data many times.
func TestNewFontsBoundsTableCopies(t *testing.T) {
	d := loadFixture(t, "fixture.ttf")
	gs := make([][]byte, 60000)
	gs[1] = []byte{0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0x39, 2}
	large := glyphFont(t, gs...)
	for _, c := range []struct {
		name string
		data []byte
		want string
	}{
		{"one kern lookup", kernFont(d, 0, 0, 1, classPairs(10000)), ""},
		{"a kern lookup 4000 times", kernFont(d, 0, 0, 4000, classPairs(10000)), "too many times"},
		{"two large fonts", collection(large, 2), ""},
		{"a large font 256 times", collection(large, 256), "too many times"},
		{"a part list 5000 times", sharedParts(t, 5000), ""},
		{"a part list 60000 times", sharedParts(t, 60000), "too many times"},
		{"a part list 5000 times in each of 9 fonts", collection(sharedParts(t, 5000), 9), "too many times"},
		{"class counts whose product wraps in 32 bits", kernFont(d, 0, 0, 1, wrapClasses()), "too many times"},
		{"a large x", oldOS2(compoundFont(t, 2, 1, maxGlyphCost/2-1), 1), ""},
		{"a large x in each of 256 fonts", collection(oldOS2(compoundFont(t, 2, 1, maxGlyphCost/2-1), 1), 256), "too many times"},
		{"a large CFF x", callFontOldOS2(t, 12, 3), ""},
		{"a large CFF x in each of 256 fonts", collection(callFontOldOS2(t, 12, 3), 256), "too many times"},
		{"a usual font with an old OS/2 table 256 times", collection(oldOS2(d, 1), 256), ""},
	} {
		var err error
		n := allocated(func() { _, err = NewFonts(c.data) })
		wrongResult := (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want)
		if wrongResult {
			t.Errorf("%s: %d byte file: error %v, want %q", c.name, len(c.data), err, c.want)
		}
		if n > 64<<20 {
			t.Errorf("%s: %d byte file: %d bytes allocated", c.name, len(c.data), n)
		}
	}
}

// callFont gives a CFF font with a square as glyph 1, and in which r has glyph 2. Glyph 2 calls a
// subroutine that calls the next one fan times, for depth levels; the last one draws 3 lines.
func callFont(t testing.TB, r rune, fan, depth int) []byte {
	index := func(items ...[]byte) []byte {
		b, at := append(u16s(len(items)), 2, 0, 1), 1
		for _, it := range items {
			at += len(it)
			b = append(b, u16s(at)...)
		}
		return append(b, bytes.Join(items, nil)...)
	}
	call := func(i int) []byte { return []byte{byte(32 + i), 29} }
	const zero, hundred, minusHundred = 139, 239, 39
	const hlineto, ret, endchar, hmoveto = 6, 11, 14, 22
	lines := []byte{hundred, hundred, minusHundred, hlineto}
	var subrs [][]byte
	for i := range depth {
		subrs = append(subrs, append(bytes.Repeat(call(i+1), fan), ret))
	}
	subrs = append(subrs, append(bytes.Clone(lines), ret))
	head := append([]byte{1, 0, 4, 2}, index([]byte("A"))...)
	tail := append([]byte{0, 0}, index(subrs...)...)
	const topSize = 7 + 4
	chars := len(head) + topSize + len(tail)
	head = append(head, index(append([]byte{28}, append(u16s(chars), 17)...))...)
	glyphs := index([]byte{endchar}, slices.Concat([]byte{zero, hmoveto}, lines, []byte{endchar}),
		slices.Concat([]byte{zero, hmoveto}, call(0), []byte{endchar}))
	m := sfntTables(loadFixture(t, "fixture.otf"))
	m["CFF "] = slices.Concat(head, tail, glyphs)
	m["cmap"] = u16s(0, 1, 3, 1, 0, 12, 6, 12, 0, int(r), 1, 2)
	m["maxp"] = u16s(0, 0x5000, 3)
	m["hmtx"] = u16s(600, 0)
	m["post"] = append([]byte{0, 3, 0, 0}, make([]byte, 28)...)
	binary.BigEndian.PutUint16(m["hhea"][34:], 1)
	return sfntBuild([]byte("OTTO"), m)
}

// callFontOldOS2 is callFont for 'x' with an OS/2 table of version 0, for which x/image loads 'x'.
func callFontOldOS2(t testing.TB, fan, depth int) []byte {
	m := sfntTables(callFont(t, 'x', fan, depth))
	m["OS/2"] = make([]byte, 78)
	return sfntBuild([]byte("OTTO"), m)
}

// TestCFFGlyphBytes checks CFF glyphs whose subroutine calls grow with each level.
func TestCFFGlyphBytes(t *testing.T) {
	const maxAlloc = 32 << 20
	withOS2 := func(r rune, os2 []byte) []byte {
		m := sfntTables(callFont(t, r, 12, 6))
		m["OS/2"] = os2
		if os2 == nil {
			delete(m, "OS/2")
		}
		return sfntBuild([]byte("OTTO"), m)
	}
	for name, data := range map[string][]byte{
		"x, old OS/2":      withOS2('x', make([]byte, 78)),
		"H, old OS/2":      withOS2('H', make([]byte, 78)),
		"x, no OS/2":       withOS2('x', nil),
		"no drawing glyph": bytes.Replace(callFont(t, 'A', 12, 6), []byte{139, 22, 239, 239, 39, 6, 14}, []byte{139, 22, 139, 139, 139, 139, 14}, 1),
	} {
		var err error
		n := allocated(func() { _, err = NewFonts(data) })
		if !errors.Is(err, errReads) || n > maxAlloc {
			t.Errorf("%s: %d byte font: error %v, %d bytes allocated", name, len(data), err, n)
		}
	}
	for _, c := range []struct {
		fan, depth int
		draws      bool
	}{{2, 1, true}, {12, 6, false}} {
		fs, err := NewFonts(collection(callFont(t, 'A', c.fan, c.depth), 2))
		if err != nil {
			t.Fatal(err)
		}
		st := Style{Font: fs[1], Size: 40, LineHeight: 40}
		var m *image.Alpha
		n := allocated(func() { m, _ = st.mask(0, 0, "A") })
		if draws := !m.Rect.Empty(); draws != c.draws || n > maxAlloc {
			t.Errorf("%d calls for %d levels: draws %v, %d bytes allocated", c.fan, c.depth, draws, n)
		}
	}
}

// TestCFFTextInParallel draws one CFF font from several goroutines.
func TestCFFTextInParallel(t *testing.T) {
	f, err := NewFont(loadFixture(t, "fixture.otf"))
	if err != nil {
		t.Fatal(err)
	}
	st := Style{Font: f, Size: 10, LineHeight: 10}
	want, _ := st.mask(0, 0, "A中")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				if got, _ := st.mask(0, 0, "A中"); !bytes.Equal(got.Pix, want.Pix) {
					t.Error("the ink changed")
				}
			}
		})
	}
	wg.Wait()
}

// TestGlyphDepthAsSfnt checks that NewFonts refuses a nested glyph when
// x/image does, with the parts before the glyph that uses them and after it.
func TestGlyphDepthAsSfnt(t *testing.T) {
	leaf := []byte{0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0x39, 2}
	part := func(g int) []byte { return []byte{0xFF, 0xFF, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, byte(g), 0, 0} }
	for levels := range 12 {
		first, last := [][]byte{leaf}, [][]byte{}
		for g := range levels {
			first, last = append(first, part(g)), append(last, part(g+1))
		}
		for name, data := range map[string][]byte{"parts first": glyphFont(t, first...), "parts last": glyphFont(t, append(last, leaf)...)} {
			f, err := opentype.Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			var want error
			var buf sfnt.Buffer
			for g := range levels + 1 {
				if _, err := f.LoadGlyph(&buf, sfnt.GlyphIndex(g), fixed.I(16), nil); err != nil {
					want = err
				}
			}
			if _, err := NewFonts(data); (err == nil) != (want == nil) {
				t.Errorf("%d levels, %s: NewFonts %v, x/image %v", levels, name, err, want)
			}
		}
	}
}

func TestKindTextOfEachFont(t *testing.T) {
	for _, c := range []struct {
		f    *Font
		want kind
	}{{Inter, kindInterText}, {InterBold, kindInterText}, {TRMNL16Bold, kindPixelText}} {
		if got := kindText(Style{Font: c.f}); got != c.want {
			t.Errorf("kindText of %p = %d, want %d", c.f, got, c.want)
		}
	}
}

// TestFitsAtTheGlyphSizeLimit checks one glyph at and above maxEm times the size in each direction.
func TestFitsAtTheGlyphSizeLimit(t *testing.T) {
	be := binary.BigEndian
	fixture, err := NewFont(loadFixture(t, "fixture.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	var buf sfnt.Buffer
	gid, err := fixture.load().GlyphIndex(&buf, 'A')
	if err != nil {
		t.Fatal(err)
	}
	const em = 64
	line := func(x0, y0, x1, y1 int16) []byte {
		g := append(be.AppendUint16(nil, 1), make([]byte, 8)...)
		g = append(g, 0, 1, 0, 0, 1, 1)
		for _, v := range []int16{x0, x1 - x0, y0, y1 - y0} {
			g = be.AppendUint16(g, uint16(v))
		}
		return g
	}
	for _, c := range []struct {
		name string
		g    []byte
		fits bool
	}{
		{"16 em wide", line(0, 0, 16*em, 0), true},
		{"17 em wide", line(0, 0, 17*em, 0), false},
		{"10 em wide at 10 em", line(10*em, 0, 20*em, 0), true},
		{"16 em high", line(0, 0, 0, 16*em), true},
		{"10 em high at 10 em down", line(0, -20*em, 0, -10*em), true},
	} {
		gs := make([][]byte, gid+1)
		gs[gid] = c.g
		m := sfntTables(glyphFont(t, gs...))
		be.PutUint16(m["head"][18:], em)
		f, err := NewFont(sfntBuild(loadFixture(t, "fixture.ttf"), m))
		if err != nil {
			t.Fatal(err)
		}
		if got := (Style{Font: f, Size: 10}).fits('A'); got != c.fits {
			t.Errorf("%s: fits %v, want %v", c.name, got, c.fits)
		}
	}
}

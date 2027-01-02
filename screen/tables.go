package screen

import (
	"encoding/binary"
	"errors"
)

const (
	maxTable  = 1 << 29
	maxCopies = 4 << 20
)

var (
	errTables = errors.New("a table is not in the file")
	errCopies = errors.New("the fonts use the same table data too many times")
)

type fontTables struct {
	data []byte
	cff  bool
	at   map[string]tableRange
}

type tableRange struct{ start, size int }

// readTables reads the directory of font i of data, which must have passed
// opentype.ParseCollection. It fails when a table is not in data.
func readTables(data []byte, i int) (fontTables, error) {
	// Step 1: find the directory.
	be, off := binary.BigEndian, 0
	if string(data[:4]) == "ttcf" {
		off = int(be.Uint32(data[12+4*i:]))
	}
	if off > len(data)-12 {
		return fontTables{}, errTables
	}
	d := data[off:]
	n := int(be.Uint16(d[4:]))
	if len(d) < 12+16*n {
		return fontTables{}, errTables
	}
	// Step 2: read each entry.
	t := fontTables{data, string(d[:4]) == "OTTO", make(map[string]tableRange, n)}
	for e := d[12 : 12+16*n]; len(e) > 0; e = e[16:] {
		start, size := be.Uint32(e[8:]), be.Uint32(e[12:])
		inFile := start <= maxTable && size <= maxTable && int(start+size) <= len(data)
		if !inFile {
			return fontTables{}, errTables
		}
		t.at[string(e[:4])] = tableRange{int(start), int(size)}
	}
	return t, nil
}

// table gives the bytes of a table, and none for a table that the font does not have.
func (t fontTables) table(tag string) []byte {
	r := t.at[tag]
	return t.data[r.start:][:r.size]
}

// loadsGlyphs reports whether the parser of x/image loads the glyphs of 'x' and 'H': it does for an
// OS/2 version below 2.
func (t fontTables) loadsGlyphs() bool {
	os2 := t.table("OS/2")
	return len(os2) < 2 || binary.BigEndian.Uint16(os2) < 2
}

// copies gives about how many bytes of the tables x/image copies when it parses the font. It stops
// soon after the first value above limit.
func (t fontTables) copies(limit int64) int64 {
	size := int64(t.at["loca"].size + t.at["cmap"].size)
	if gpos := t.at["GPOS"]; gpos.size > 0 {
		size += fontBytes(t.data).kernCopies(gpos.start, limit)
	}
	return size
}

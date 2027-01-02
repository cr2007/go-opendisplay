package screen

import "encoding/binary"

type fontBytes []byte

func (d fontBytes) u16(at int) int {
	if at < 0 || at > len(d)-2 {
		return 0
	}
	return int(binary.BigEndian.Uint16(d[at:]))
}

func (d fontBytes) u32(at int) uint32 {
	return uint32(d.u16(at))<<16 | uint32(d.u16(at+2))
}

// kernCopies gives about how many bytes x/image copies for the kern pairs of the GPOS table at
// base. It stops soon after the first value above limit.
func (d fontBytes) kernCopies(base int, limit int64) int64 {
	features, lookups := base+d.u16(base+6), base+d.u16(base+8)
	lang := d.langSys(base+d.u16(base+4), "latn")
	if d.u16(lang+4) == 0 {
		lang = d.langSys(base+d.u16(base+4), "DFLT")
	}
	var size int64
	for i := range d.u16(lang + 4) {
		record := features + 2 + 6*d.u16(lang+6+2*i)
		if d.u32(record) != binary.BigEndian.Uint32([]byte("kern")) {
			continue
		}
		list := features + d.u16(record+4)
		for k := range d.u16(list + 2) {
			if size > limit {
				return size
			}
			size += d.lookupCopies(lookups+d.u16(lookups+2+2*d.u16(list+4+2*k)), limit)
		}
	}
	return size
}

// langSys gives the place of the default language table of a script, and the end of the data when
// the script list at scripts has none.
func (d fontBytes) langSys(scripts int, tag string) int {
	for i := range d.u16(scripts) {
		if record := scripts + 2 + 6*i; d.u32(record) == binary.BigEndian.Uint32([]byte(tag)) {
			script := scripts + d.u16(record+4)
			if script == scripts || d.u16(script) == 0 {
				break
			}
			return script + d.u16(script)
		}
	}
	return len(d)
}

// lookupCopies gives about how many bytes x/image copies for one lookup table. It stops soon after
// the first value above limit.
func (d fontBytes) lookupCopies(lookup int, limit int64) int64 {
	const entry, pairs, extension = 64, 2, 9
	size, kind := int64(entry), d.u16(lookup)
	if kind != pairs && kind != extension {
		return size
	}
	for i := range d.u16(lookup + 4) {
		if size > limit {
			break
		}
		sub := lookup + d.u16(lookup+6+2*i)
		if kind == extension {
			sub += int(d.u32(sub + 4))
		}
		size += entry + d.pairCopies(sub)
	}
	return size
}

// pairCopies gives about how many bytes x/image copies for the pair table at sub.
func (d fontBytes) pairCopies(sub int) int64 {
	size := d.listSize(sub+d.u16(sub+2), 2)
	switch d.u16(sub) {
	case 1:
		last, n := 0, d.u16(sub+8)
		for i := range n {
			last = max(last, d.u16(sub+10+2*i))
		}
		size += int64(2*n + last + 4*d.u16(sub+last))
	case 2:
		size += int64(int(float64(d.u16(sub+12)) * float64(d.u16(sub+14)) * 2))
		size += d.listSize(sub+d.u16(sub+8), 4) + d.listSize(sub+d.u16(sub+10), 4)
	}
	return size
}

// listSize gives the size of the glyph list at list: format 1 has 2 bytes for each glyph, with the
// count at offset count, and format 2 has ranges of 6 bytes.
func (d fontBytes) listSize(list, count int) int64 {
	if d.u16(list) == 1 {
		return 2 * int64(d.u16(list+count))
	}
	return 6 * int64(d.u16(list+2))
}

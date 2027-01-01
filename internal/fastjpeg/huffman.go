package fastjpeg

import "encoding/binary"

const lutBits = 11

var place = [128]uint8{
	0, 0, 8, 1, 2, 9, 16, 24, 17, 10, 3, 4, 11, 18, 25, 32, 40,
	33, 26, 19, 12, 5, 6, 13, 20, 27, 34, 41, 48, 56, 49, 42, 35,
	28, 21, 14, 7, 15, 22, 29, 36, 43, 50, 57, 58, 51, 44, 37, 30,
	23, 31, 38, 45, 52, 59, 60, 53, 46, 39, 47, 54, 61, 62, 55, 63,
}

type table struct {
	lut   [1 << lutBits]entry
	limit [17]uint32
	shift [17]uint32
	vals  [256]byte
}

type entry uint32

const (
	endOfBlock entry = 1 << 5
	badCode    entry = 127 << 5
)

// newEntry packs a code of n bits for the symbol run<<4 | size: the bits of the
// code with its value, run+1, the size, and the value when it is known.
func newEntry(n uint32, symbol byte) entry {
	size := uint32(symbol & 15)
	return entry(n + size | (uint32(symbol>>4)+1)<<5 | size<<12)
}

func (e entry) bits() int    { return int(e & 31) }
func (e entry) step() int    { return int(e >> 5 & 127) }
func (e entry) size() int    { return int(e >> 12 & 15) }
func (e entry) value() int32 { return int32(e) >> 16 }

// extend gives the value of the low size bits of v.
func extend(v uint32, size int) int32 {
	x := int32(v & (1<<(size&31) - 1))
	return x + (x>>((size-1)&31)-1)&(1-1<<(size&31))
}

// build makes the table from the count of codes of each length and the symbols. It
// reports false for a symbol that a baseline file does not use, and when the codes
// do not fit in their length.
func (t *table) build(counts, vals []byte, dc bool) bool {
	for _, v := range vals {
		run, size := v>>4, v&15
		runOnly := size == 0 && run > 0 && run < 15
		unused := runOnly || dc && run > 0
		if unused {
			return false
		}
	}
	*t = table{}
	copy(t.vals[:], vals)
	code, at := uint32(0), uint32(0)
	for n := uint32(1); n <= 16; n++ {
		code <<= 1
		t.shift[n] = at - code
		for range counts[n-1] {
			if code >= 1<<n {
				return false
			}
			if n <= lutBits {
				t.expand(code, n, t.vals[at])
			}
			code++
			at++
		}
		t.limit[n] = code << (16 - n)
	}
	return true
}

// expand fills each place of the table that starts with code.
func (t *table) expand(code, n uint32, symbol byte) {
	free := lutBits - n
	e := newEntry(n, symbol)
	for low := range uint32(1) << free {
		at := code<<free | low
		t.lut[at] = e
		if size := e.size(); size > 0 && e.bits() <= lutBits {
			v := extend(low>>(free-uint32(size)), size)
			t.lut[at] = e | entry(uint32(v)<<16)
		}
	}
}

// long finds the code of more than lutBits bits that the 16 bits of top start with.
// It gives badCode when there is none.
func (t *table) long(top uint16) entry {
	for n := uint32(lutBits + 1); n <= 16; n++ {
		if uint32(top) < t.limit[n] {
			return newEntry(n, t.vals[uint8(uint32(top)>>(16-n)+t.shift[n])])
		}
	}
	return badCode
}

type reader struct {
	buf  []byte
	size int
	pos  int
	acc  uint64
	n    int
}

// atEnd reports whether the read bits end in the last byte of the data.
func (r *reader) atEnd() bool {
	return r.pos-r.n/8 == r.size
}

// block reads the coefficients of one block of c. It gives the index after the last
// coefficient, and more than 64 for a fault.
func (r *reader) block(c *component) int {
	buf, pos, acc, n := r.buf, r.pos, r.acc, r.n-lutBits
	// Step 1: Read the first coefficient.
	if n < 32-lutBits {
		acc = acc<<32 | uint64(binary.BigEndian.Uint32(buf[pos:pos+4:pos+4]))
		pos += 4
		n += 32
	}
	e := c.dc.lut[acc>>(n&63)&(1<<lutBits-1)]
	if e == 0 {
		e = c.dc.long(uint16(acc >> ((n + lutBits - 16) & 63)))
	}
	n -= e.bits()
	c.pred += extend(uint32(acc>>((n+lutBits)&63)), e.size())
	c.coeffs[0] = c.pred * c.quant[1]
	// Step 2: Read the other coefficients.
	k, ac := e.step(), c.ac
	for k < 64 {
		if n < 32-lutBits {
			acc = acc<<32 | uint64(binary.BigEndian.Uint32(buf[pos:pos+4:pos+4]))
			pos += 4
			n += 32
		}
		e := ac.lut[acc>>(n&63)&(1<<lutBits-1)]
		v := e.value()
		if v == 0 {
			if e == 0 {
				e = ac.long(uint16(acc >> ((n + lutBits - 16) & 63)))
			}
			if e&^31 == endOfBlock {
				n -= e.bits()
				break
			}
			v = extend(uint32(acc>>((n-e.bits()+lutBits)&63)), e.size())
		}
		n -= e.bits()
		k += e.step()
		c.coeffs[place[k&127]&63] = v * c.quant[k&127]
	}
	r.pos, r.acc, r.n = pos, acc, n+lutBits
	return k
}

package fastjpeg

import "encoding/binary"

const (
	dcBits = 9
	acBits = 11
)

var place = [128]uint8{
	0, 0, 8, 1, 2, 9, 16, 24, 17, 10, 3, 4, 11, 18, 25, 32, 40,
	33, 26, 19, 12, 5, 6, 13, 20, 27, 34, 41, 48, 56, 49, 42, 35,
	28, 21, 14, 7, 15, 22, 29, 36, 43, 50, 57, 58, 51, 44, 37, 30,
	23, 31, 38, 45, 52, 59, 60, 53, 46, 39, 47, 54, 61, 62, 55, 63,
}

type symbols uint64

const (
	endOfBlock symbols = 1 << 44
	badCode    symbols = 127 << 8
)

type (
	dcLookup [1 << dcBits]symbols
	acLookup [1 << acBits]symbols
)

type table struct {
	bits  uint32
	lut   []symbols
	limit [17]uint32
	shift [17]uint32
	vals  [256]byte
}

// single packs a code of n bits for the symbol run<<4 | size: the bits of the code with
// its value, from bit 8 run+1, and from bit 48 the size. A known value goes to the bits
// from 16 and from 48.
func single(n uint32, symbol byte) symbols {
	if symbol == 0 {
		return symbols(n) | endOfBlock
	}
	size := symbols(symbol & 15)
	return symbols(n) + size | symbols(symbol>>4+1)<<8 | size<<48
}

func (x symbols) value() int32 { return int32(int16(x >> 16)) }

// extend gives the value of the low size bits of v.
func extend(v uint32, size int) int32 {
	x := int32(v & (1<<(size&31) - 1))
	return x + (x>>((size-1)&31)-1)&(1-1<<(size&31))
}

// build makes the table from the count of codes of each length and the symbols. It
// reports false for a symbol that a baseline file does not use, and when the codes
// do not fit in their length.
func (t *table) build(counts, vals []byte, dc bool) bool {
	*t = table{bits: acBits, lut: t.lut}
	if dc {
		t.bits = dcBits
	}
	if t.lut == nil {
		t.lut = make([]symbols, 1<<t.bits)
	}
	clear(t.lut)
	copy(t.vals[:], vals)
	code, at := uint32(0), uint32(0)
	for n := uint32(1); n <= 16; n++ {
		code <<= 1
		t.shift[n] = at - code
		for range counts[n-1] {
			if code >= 1<<n || !baseline(t.vals[at], dc) {
				return false
			}
			if n <= t.bits {
				t.expand(code, n, t.vals[at], dc)
			}
			code++
			at++
		}
		t.limit[n] = code << (16 - n)
	}
	return true
}

// baseline reports whether a baseline file uses the symbol.
func baseline(symbol byte, dc bool) bool {
	run, size := symbol>>4, symbol&15
	runOnly := size == 0 && run > 0 && run < 15
	return !runOnly && (!dc || run == 0)
}

// expand fills each place of the table that starts with code. The first coefficient of
// a block needs no value.
func (t *table) expand(code, n uint32, symbol byte, dc bool) {
	free, size := t.bits-n, uint32(symbol&15)
	places, x := t.lut[code<<free:][:1<<free], single(n, symbol)
	known := !dc && size > 0 && size <= free
	for low := range places {
		places[low] = x
		if known {
			v := symbols(uint16(extend(uint32(low)>>(free-size), int(size))))
			places[low] = x&0xffff | v<<16 | v<<48
		}
	}
}

// long finds the code of more than t.bits bits that the 16 bits of top start with.
// It gives badCode when there is none.
func (t *table) long(top uint16) symbols {
	for n := t.bits + 1; n <= 16; n++ {
		if uint32(top) < t.limit[n] {
			return single(n, t.vals[uint8(uint32(top)>>(16-n)+t.shift[n])])
		}
	}
	return badCode
}

// pairs gives the table with two symbols in each place that has the bits of both. The
// second one has its step from bit 32, its bits from bit 40 and its value from bit 48.
func (l *acLookup) pairs() *acLookup {
	p := new(acLookup)
	for i, x := range l {
		p[i] = x
		next := l[i<<(x&63)&(1<<acBits-1)]
		if x.value() == 0 || x&63+next&63 > acBits {
			continue
		}
		both := x + next&63*(1+1<<40)
		if next&endOfBlock != 0 {
			p[i] = both | endOfBlock
		} else if next.value() != 0 {
			p[i] = both&(1<<48-1) | next>>8&127<<32 | next>>16<<48
		}
	}
	return p
}

type reader struct {
	buf  []byte
	size int
	pos  int
	acc  uint64
	n    symbols
}

// bit gives the number of bits that were read.
func (r *reader) bit() int { return 8*r.pos - int(r.n) }

// seek goes to a bit of buf.
func (r *reader) seek(bit int) {
	r.pos, r.n = bit/8+1, symbols(8-bit%8)
	r.acc = uint64(r.buf[r.pos-1]) << (64 - r.n)
}

// refill adds bytes of buf to acc, so that at least 56 bits are there. Only the low 6
// bits of n count.
func refill(buf []byte, pos int, acc uint64, n symbols) (int, uint64, symbols) {
	n &= 63
	acc |= binary.BigEndian.Uint64(buf[pos:pos+8:pos+8]) >> n
	return pos + int((63-n)>>3), acc, n | 56
}

// block reads the coefficients of one block of c into b, which is zero. It gives the
// index after the last coefficient, and more than 64 for a fault.
func (r *reader) block(c *component, b *[64]int32) int {
	// Step 1: Read the first coefficient.
	buf := r.buf
	pos, acc, n := refill(buf, r.pos, r.acc, r.n)
	x := (*dcLookup)(c.dc.lut)[acc>>(64-dcBits)]
	if x == 0 {
		x = c.dc.long(uint16(acc >> 48))
	}
	c.pred += extend(uint32(acc>>((64-x)&63)), int(x>>48))
	b[0] = c.pred * int32(c.scale[1]>>8)
	acc <<= x & 63
	n -= x
	k, scale, pairs := x>>8|1, &c.scale, c.pairs
	// Step 2: Read the other coefficients. Only the low bits of n and k count.
	for left := 2; uint8(k) < 64; left-- {
		if left == 0 {
			pos, acc, n = refill(buf, pos, acc, n)
			left = 5
		}
		x = pairs[acc>>(64-acBits)]
		v := x.value()
		if v == 0 {
			if x == 0 {
				pos, acc, n = refill(buf, pos, acc, n)
				x = c.ac.long(uint16(acc >> 48))
			}
			if x&endOfBlock != 0 {
				acc <<= x & 63
				n -= x
				break
			}
			pos, acc, n = refill(buf, pos, acc, n)
			v = extend(uint32(acc>>((64-x)&63)), int(x>>48))
			acc <<= x & 63
			n -= x
			k += x >> 8
			s := scale[k&127]
			b[s&63] = v * int32(s>>8)
			left = 3
			continue
		}
		acc <<= x & 63
		n -= x
		k += x >> 8
		s := scale[k&127]
		b[s&63] = v * int32(s>>8)
		k += x >> 32
		s = scale[k&127]
		b[s&63] = int32(int64(x)>>48) * int32(s>>8)
		if x&endOfBlock != 0 {
			break
		}
	}
	// Step 3: Give back the second symbol after a full block.
	if first := k - x>>32; uint8(first) >= 64 {
		b[0] = c.pred * int32(c.scale[1]>>8)
		r.seek(8*pos - int((n+x>>40&15)&63))
		return int(uint8(first))
	}
	r.pos, r.acc, r.n = pos, acc, n&63
	return int(uint8(k))
}

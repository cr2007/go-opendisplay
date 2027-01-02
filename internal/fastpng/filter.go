package fastpng

import (
	"encoding/binary"
	"image"
)

const (
	low8  = 0x00ff00ff00ff00ff
	low7  = 0x7f7f7f7f7f7f7f7f
	pixel = 4
)

type rows struct {
	img      image.Image
	pix      []byte
	up       []byte
	stride   int
	height   int
	channels int
	size     int
	alpha    uint32
	y        int
	sum      uint32
}

// write adds a part to the checksum and undoes the filter of each whole row in
// it. It gives false for a bad filter.
func (s *rows) write(p *part) bool {
	s.sum = adler(s.sum, p.out[p.seen:p.end])
	for r, size := p.r, uint(s.size); s.y < s.height && p.end-r >= size; {
		n := s.undo(p.out[r : p.end+slack])
		if n == 0 {
			return false
		}
		r += uint(n) * size
		s.y += n
		s.up = s.pix[(s.y-1)*s.stride:][:s.stride]
	}
	return true
}

// undo writes the pixels of the first rows in data, and gives their number: 1 to
// 4, or 0 for a bad filter.
func (s *rows) undo(data []byte) int {
	one, filter, row := s.pix[s.y*s.stride:][:s.stride], data[0], data[1:]
	switch {
	case filter > 4:
		return 0
	case s.channels == 1:
		undoBytes(one, s.up, row, filter)
	case filter == 4:
		return s.paeths(data)
	case filter == 0:
		widen(one, row, s.channels, s.alpha)
	default:
		undoRow(one, s.up, row, int(filter), s.channels, s.alpha)
	}
	return 1
}

// paeths undoes the Paeth filter of the first rows in data, and gives their
// number: 4 or 2 rows at once where that is possible.
func (s *rows) paeths(data []byte) int {
	n, dst := 1, s.pix[s.y*s.stride:]
	for n < 4 && s.y+n < s.height && len(data)-slack >= (n+1)*s.size && data[n*s.size] == 4 {
		n++
	}
	four := n == 4 && s.y > 0
	if four && paethFour(s.pix[(s.y-1)*s.stride:][:5*s.stride], data, s.size, s.channels, s.alpha) {
		return 4
	}
	if n > 1 {
		paethPair(dst[:2*s.stride], s.up, data[1:], data[1+s.size:], s.channels, s.alpha)
		return 2
	}
	paeth(dst[:s.stride], s.up, data[1:], s.channels, s.alpha, 0)
	return 1
}

var unfilter = [4]func(dst, up []byte, left uint32){1: undoSub, 2: undoUp, 3: undoAverage}

// plainRow undoes filter 1, 2 or 3 of a row.
func plainRow(dst, up, row []byte, filter, channels int, alpha uint32) {
	widen(dst, row, channels, 0)
	unfilter[filter](dst, up, alpha)
}

// widen copies row to dst and gives each pixel of 3 bytes alpha as byte 4.
func widen(dst, row []byte, channels int, alpha uint32) {
	if channels == pixel {
		copy(dst, row)
		return
	}
	i, j, both := 0, 0, uint64(alpha)<<32|uint64(alpha)
	for ; i+8 <= len(dst); i, j = i+8, j+6 {
		x := binary.LittleEndian.Uint64(row[j : j+8 : j+8])
		binary.LittleEndian.PutUint64(dst[i:i+8:i+8], x&0xffffff|x<<8&(0xffffff<<32)|both)
	}
	if i < len(dst) {
		binary.LittleEndian.PutUint32(dst[i:], binary.LittleEndian.Uint32(row[j:])&0xffffff|alpha)
	}
}

// add adds the eight bytes of a and b, each one without a carry.
func add(a, b uint64) uint64 {
	return a&low7 + b&low7 ^ (a^b)&^low7
}

func undoSub(dst, _ []byte, left uint32) {
	a := uint64(left)
	for i := 0; i+4 <= len(dst); i += 4 {
		p := dst[i : i+4 : i+4]
		a = add(a, uint64(binary.LittleEndian.Uint32(p)))
		binary.LittleEndian.PutUint32(p, uint32(a))
	}
}

func undoUp(dst, up []byte, _ uint32) {
	up = up[:len(dst)]
	i := 0
	for ; i+8 <= len(dst); i += 8 {
		p, b := dst[i:i+8:i+8], up[i:i+8:i+8]
		binary.LittleEndian.PutUint64(p, add(binary.LittleEndian.Uint64(p), binary.LittleEndian.Uint64(b)))
	}
	if i < len(dst) {
		p, b := dst[i:], up[i:]
		x := add(uint64(binary.LittleEndian.Uint32(p)), uint64(binary.LittleEndian.Uint32(b)))
		binary.LittleEndian.PutUint32(p, uint32(x))
	}
}

func undoAverage(dst, up []byte, left uint32) {
	up = up[:len(dst)]
	a := spread(left)
	for i := 0; i+4 <= len(dst); i += 4 {
		p, b := dst[i:i+4:i+4], up[i:i+4:i+4]
		x := spread(binary.LittleEndian.Uint32(p))
		a = (a + spread(binary.LittleEndian.Uint32(b)) + 2*x) >> 1 & low8
		binary.LittleEndian.PutUint32(p, uint32(a|a>>24))
	}
}

// spread puts bytes 0, 2, 1 and 3 of x in lanes of 16 bits.
func spread(x uint32) uint64 {
	return uint64(x&0x00ff00ff) | uint64(x&0xff00ff00)<<24
}

// undoBytes undoes the filter of a row with one byte for each pixel.
func undoBytes(dst, up, row []byte, filter byte) {
	a, c := uint8(0), uint8(0)
	up, row = up[:len(dst)], row[:len(dst)]
	for i := range dst {
		b, p := up[i], uint8(0)
		switch filter {
		case 1:
			p = a
		case 2:
			p = b
		case 3:
			p = uint8((int(a) + int(b)) / 2)
		case 4:
			p = uint8(nearest(int(a), int(b), int(c)))
		}
		a, c = row[i]+p, b
		dst[i] = a
	}
}

// nearest gives the Paeth prediction: a, b or c, the one nearest to a+b-c.
func nearest(a, b, c int) int {
	lo, hi, t := min(a, b), max(a, b), 3*c-a-b
	if hi <= t {
		c = lo
	}
	if t <= lo {
		c = hi
	}
	return c
}

// paeth undoes the Paeth filter of a row from pixel first on. The pixels before
// it are done.
func paeth(dst, up, row []byte, channels int, alpha uint32, first int) {
	var a, c [pixel]int
	for k := range pixel {
		if first > 0 {
			a[k], c[k] = int(dst[pixel*first-pixel+k]), int(up[pixel*first-pixel+k])
		}
	}
	a0, a1, a2, a3, c0, c1, c2, c3 := a[0], a[1], a[2], a[3], c[0], c[1], c[2], c[3]
	up = up[:len(dst)]
	for i, j := pixel*first, channels*first; i+4 <= len(dst); i, j = i+4, j+channels {
		x, b := row[j:j+4:j+4], up[i:i+4:i+4]
		b0, b1, b2 := int(b[0]), int(b[1]), int(b[2])
		a0 = int(x[0] + uint8(nearest(a0, b0, c0)))
		a1 = int(x[1] + uint8(nearest(a1, b1, c1)))
		a2 = int(x[2] + uint8(nearest(a2, b2, c2)))
		c0, c1, c2 = b0, b1, b2
		v := uint32(a0) | uint32(a1)<<8 | uint32(a2)<<16 | alpha
		if alpha == 0 {
			b3 := int(b[3])
			a3 = int(x[3] + uint8(nearest(a3, b3, c3)))
			c3 = b3
			v |= uint32(a3) << 24
		}
		binary.LittleEndian.PutUint32(dst[i:], v)
	}
}

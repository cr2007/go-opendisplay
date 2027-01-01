package fastjpeg

import "encoding/binary"

const (
	cos1         = 1130768441178740757
	sin1         = 224923827593068887
	cos3         = 958619196450722178
	sin3         = 640528868967736374
	sqrt2inv     = 815238614083298888
	sqrt2invCos6 = 311978311033955632
	sqrt2invSin6 = 753182269664427492
)

// fixed rounds x, which has 60 bits after the point, to the given bits.
func fixed(x uint64, bits int) int32 {
	return int32((x + 1<<(59-bits)) >> (60 - bits))
}

// rotate gives x0*c + x1*s and x1*c - x0*s.
func rotate(x0, x1, c, s int32) (int32, int32) {
	sum := c * (x0 + x1)
	return sum + (s-c)*x1, sum - (c+s)*x0
}

// clamp moves v from the middle of the range to a sample.
func clamp(v int32) uint8 {
	return uint8(max(0, min(255, v+128)))
}

// flat stores a block that has only the first coefficient.
func flat(dst []byte, stride int, dc int32) {
	row := uint64(clamp((dc<<17+1<<19)>>2>>18)) * 0x0101010101010101
	for y := range 8 {
		binary.LittleEndian.PutUint64(dst[y*stride:], row)
	}
}

// plainIDCT stores the samples of the block b. It has the integer steps of
// image/jpeg. The rows of the block are the columns of b.
func plainIDCT(dst []byte, stride int, b *[64]int32) {
	var t [64]int32
	// Step 1: Transform the rows.
	for i := range 8 {
		x0, x7, x2, x5 := b[i]<<17, b[8+i]<<7, b[16+i], b[24+i]*fixed(sqrt2inv, 8)
		x1, x6, x3, x4 := b[32+i]<<17, b[40+i]*fixed(sqrt2inv, 8), b[48+i], b[56+i]<<7
		x0, x1 = x0+x1, x0-x1
		x2, x3 = rotate(x2, x3, fixed(sqrt2invCos6, 18), -fixed(sqrt2invSin6, 18))
		x1, x2 = x1+x2, x1-x2
		x0, x3 = x0+x3, x0-x3
		x7, x4 = x7+x4, x7-x4
		x7, x5 = x7+x5, x7-x5
		x4, x6 = x4+x6, x4-x6
		x4, x7 = rotate(x4>>2, x7>>2, fixed(cos3, 12), -fixed(sin3, 12))
		x5, x6 = rotate(x5>>2, x6>>2, fixed(cos1, 12), -fixed(sin1, 12))
		r := t[8*i:][:8]
		r[0], r[7] = x0+x7, x0-x7
		r[1], r[6] = x1+x6, x1-x6
		r[2], r[5] = x2+x5, x2-x5
		r[3], r[4] = x3+x4, x3-x4
	}
	*b = [64]int32{}
	// Step 2: Transform the columns.
	for i := range 8 {
		x0, x7, x2, x5 := t[i]+1<<19, t[8+i], t[16+i]>>13, t[24+i]>>13*fixed(sqrt2inv, 14)
		x1, x6, x3, x4 := t[32+i], t[40+i]>>13*fixed(sqrt2inv, 14), t[48+i]>>13, t[56+i]
		x0, x1 = (x0+x1)>>2, (x0-x1)>>2
		x2, x3 = rotate(x2, x3, fixed(sqrt2invCos6, 12), -fixed(sqrt2invSin6, 12))
		x1, x2 = x1+x2, x1-x2
		x0, x3 = x0+x3, x0-x3
		x7, x4 = x7+x4, x7-x4
		x7, x5 = x7+x5, x7-x5
		x4, x6 = x4+x6, x4-x6
		x4, x7 = rotate(x4>>14, x7>>14, fixed(cos3, 12), -fixed(sin3, 12))
		x5, x6 = rotate(x5>>14, x6>>14, fixed(cos1, 12), -fixed(sin1, 12))
		dst[i], dst[7*stride+i] = clamp((x0+x7)>>18), clamp((x0-x7)>>18)
		dst[stride+i], dst[6*stride+i] = clamp((x1+x6)>>18), clamp((x1-x6)>>18)
		dst[2*stride+i], dst[5*stride+i] = clamp((x2+x5)>>18), clamp((x2-x5)>>18)
		dst[3*stride+i], dst[4*stride+i] = clamp((x3+x4)>>18), clamp((x3-x4)>>18)
	}
}

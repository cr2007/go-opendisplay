package fastpng

import "encoding/binary"

const (
	adlerMod   = 65521
	adlerBlock = 1024
	laneBlock  = 128
)

// adler adds p to the Adler-32 sum of the bytes before it.
func adler(sum uint32, p []byte) uint32 {
	s1, s2 := uint64(sum&0xffff), uint64(sum>>16)
	for ; len(p) >= adlerBlock; p = p[adlerBlock:] {
		one, two := adlerSums((*[adlerBlock]byte)(p))
		s2 = (s2 + adlerBlock*s1 + two) % adlerMod
		s1 = (s1 + one) % adlerMod
	}
	for _, x := range p {
		s1 += uint64(x)
		s2 += s1
	}
	return uint32(s2%adlerMod<<16 | s1%adlerMod)
}

// plainSums gives the sum of the bytes of p, and the sum of each byte times its
// distance to the end of p.
func plainSums(p *[adlerBlock]byte) (one, two uint64) {
	for i := 0; i < adlerBlock; i += laneBlock {
		a, b := laneSums((*[laneBlock]byte)(p[i:]))
		two += laneBlock*one + b
		one += a
	}
	return one, two
}

// laneSums is plainSums for a part. Lanes of 16 bits are wide enough for it.
func laneSums(p *[laneBlock]byte) (one, two uint64) {
	var even, odd, evens, odds uint64
	for i := 0; i < laneBlock; i += 8 {
		x := binary.LittleEndian.Uint64(p[i : i+8])
		evens += even
		odds += odd
		even += x & low8
		odd += x >> 8 & low8
	}
	one = lanes(even) + lanes(odd)
	weights := 8*(even&0xffff+odd&0xffff) + 6*(even>>16&0xffff+odd>>16&0xffff) +
		4*(even>>32&0xffff+odd>>32&0xffff) + 2*(even>>48+odd>>48) - lanes(odd)
	return one, 8*(lanes(evens)+lanes(odds)) + weights
}

// lanes adds the four lanes of 16 bits of x.
func lanes(x uint64) uint64 {
	x = x&0x0000ffff0000ffff + x>>16&0x0000ffff0000ffff
	return x&0xffffffff + x>>32
}

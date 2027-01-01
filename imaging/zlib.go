package imaging

import (
	"encoding/binary"
	"hash/adler32"
	"math/bits"
	"slices"
)

// FirmwareWindowBits is the largest DEFLATE window the firmware accepts.
// uzlib is built with a 9-bit window and rejects headers that advertise more.
const FirmwareWindowBits = 9

const (
	window    = 1 << FirmwareWindowBits
	minMatch  = 3
	maxMatch  = 258
	maxChain  = 128
	niceMatch = 128
	lazyLimit = 16
	goodMatch = 8
	hashBits  = 14
	blockToks = 1 << 14
)

// Compress returns a zlib stream for the firmware. The header advertises a
// 512-byte window and no match distance is larger than 512. It replaces
// compress_image_data(data, level=6, window_bits=9), which Go compress/zlib
// cannot do because it always uses a 32 KB window.
func Compress(data []byte) []byte {
	cmf := byte((FirmwareWindowBits-8)<<4 | 8)
	flg := byte(2 << 6)
	flg += byte(31 - (uint(cmf)<<8|uint(flg))%31)
	w := &bitWriter{out: []byte{cmf, flg}}
	toks := lz77(data)
	pos := 0
	for start := 0; start == 0 || start < len(toks); start += blockToks {
		end := min(start+blockToks, len(toks))
		n := 0
		for _, t := range toks[start:end] {
			n += t.size()
		}
		writeBlock(w, toks[start:end], data[pos:pos+n], end == len(toks))
		pos += n
	}
	w.flush()
	s := adler32.Checksum(data)
	return append(w.out, byte(s>>24), byte(s>>16), byte(s>>8), byte(s))
}

// ZlibWindowBits returns the window size in bits that a zlib header
// advertises. ok is false for an unknown header.
func ZlibWindowBits(data []byte) (bits int, ok bool) {
	if len(data) < 2 {
		return 0, false
	}
	cmf, flg := int(data[0]), int(data[1])
	unknownHeader := cmf&0x0F != 8 || (cmf<<8+flg)%31 != 0 || flg&0x20 != 0
	if unknownHeader {
		return 0, false
	}
	bits = cmf>>4 + 8
	return bits, bits <= 15
}

type token struct{ length, dist uint16 }

// size gives the number of input bytes that the token covers.
func (t token) size() int {
	if t.length == 0 {
		return 1
	}
	return int(t.length)
}

const ringSize = 2 * window

type matcher struct {
	data     []byte
	end      int
	head     [1 << hashBits]int32
	prev     [ringSize]int32
	inserted int
}

// newMatcher puts data at the position ringSize. So the zero of an empty chain
// is outside each window, and a read of 8 bytes stays in the slice.
func newMatcher(data []byte) *matcher {
	m := &matcher{data: make([]byte, ringSize+len(data)+8), end: ringSize + len(data), inserted: ringSize}
	copy(m.data[ringSize:], data)
	return m
}

// insert adds the next position to its hash chain, and gives the one before it
// in the chain.
func (m *matcher) insert() int {
	i := m.inserted
	h := binary.BigEndian.Uint32(m.data[i:]) >> 8 * 2654435761 >> (32 - hashBits)
	last := m.head[h]
	m.prev[i&(ringSize-1)], m.head[h] = last, int32(i)
	m.inserted = i + 1
	return int(last)
}

// find gives the length and distance of the longest match at i that is longer
// than prevLen, or 0, 0. A prevLen of at least goodMatch shortens the search.
func (m *matcher) find(i, prevLen int) (int, int) {
	limit := min(maxMatch, m.end-i)
	if limit <= max(prevLen, minMatch-1) {
		return 0, 0
	}
	for m.inserted < i {
		m.insert()
	}
	c := m.insert()
	if i-c > window {
		return 0, 0
	}
	if prevLen >= goodMatch {
		return m.longest(c, i, limit, prevLen, maxChain/4)
	}
	return m.longest(c, i, limit, max(prevLen, minMatch-1), maxChain)
}

// longest looks for a match at i that is longer than best, in at most chain
// positions of the hash chain from c.
func (m *matcher) longest(c, i, limit, best, chain int) (length, dist int) {
	// Step 1: Get the 4 bytes that end at the first byte after best. With a best of 2 there are only 3.
	tail, mask := binary.LittleEndian.Uint32(m.data[i+best-3:]), ^uint32(0)
	if best < minMatch {
		mask <<= 8
	}
	// Step 2: Compare each position that has the same bytes there.
	for ; i-c <= window && chain > 0; c, chain = int(m.prev[c&(ringSize-1)]), chain-1 {
		if (binary.LittleEndian.Uint32(m.data[c+best-3:])^tail)&mask != 0 {
			continue
		}
		if l := m.common(c, i, limit); l > best {
			best, length, dist = l, l, i-c
			if l >= min(niceMatch, limit) {
				break
			}
			tail, mask = binary.LittleEndian.Uint32(m.data[i+best-3:]), ^uint32(0)
		}
	}
	return length, dist
}

// common gives the count of equal bytes at a and at b, up to limit.
func (m *matcher) common(a, b, limit int) int {
	for n := 0; n < limit; n += 8 {
		x := binary.LittleEndian.Uint64(m.data[a+n:]) ^ binary.LittleEndian.Uint64(m.data[b+n:])
		if x != 0 {
			return min(n+bits.TrailingZeros64(x)/8, limit)
		}
	}
	return limit
}

// lz77 gives the tokens of data, with lazy matching.
// A token with length 0 is a literal, and its dist field holds the byte.
func lz77(data []byte) []token {
	m := newMatcher(data)
	var toks []token
	for i := ringSize; i < m.end; {
		l, d := m.find(i, 0)
		for l > 0 && l < lazyLimit && i+1 < m.end {
			l2, d2 := m.find(i+1, l)
			if l2 <= l {
				break
			}
			toks = append(toks, token{0, uint16(m.data[i])})
			i++
			l, d = l2, d2
		}
		if l == 0 {
			toks = append(toks, token{0, uint16(m.data[i])})
			i++
			continue
		}
		toks = append(toks, token{uint16(l), uint16(d)})
		i += l
	}
	return toks
}

type bitWriter struct {
	out   []byte
	bits  uint64
	nbits uint
}

// write appends the low n bits of v, least significant bit first. n is 56 at most.
func (w *bitWriter) write(v uint64, n uint) {
	w.bits |= v << w.nbits
	w.nbits += n
	w.out = binary.LittleEndian.AppendUint64(w.out, w.bits)[:len(w.out)+int(w.nbits/8)]
	w.bits >>= w.nbits &^ 7
	w.nbits %= 8
}

// flush pads the output to a full byte.
func (w *bitWriter) flush() {
	if w.nbits > 0 {
		w.out = append(w.out, byte(w.bits))
	}
	w.bits, w.nbits = 0, 0
}

var (
	lenBase   = [29]uint16{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
	lenExtra  = [29]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
	distBase  = [18]uint16{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385}
	distExtra = [18]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7}
	clOrder   = [19]int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
	clExtra   = [19]uint8{16: 2, 17: 3, 18: 7}
)

var lenCode, distCode = codesOf(lenBase[:], maxMatch), codesOf(distBase[:], window)

// codesOf gives the index in base for each value up to last.
func codesOf(base []uint16, last int) []uint8 {
	codes := make([]uint8, last+1)
	c := 0
	for v := range codes {
		if c+1 < len(base) && int(base[c+1]) <= v {
			c++
		}
		codes[v] = uint8(c)
	}
	return codes
}

// huffLengths gives a Huffman code length of at most limit bits for each symbol.
// At least two symbols get a code.
func huffLengths(freq []int, limit int) []uint8 {
	f := append([]int(nil), freq...)
	used := 0
	for _, v := range f {
		if v > 0 {
			used++
		}
	}
	for i := 0; used < 2; i++ {
		if f[i] == 0 {
			f[i] = 1
			used++
		}
	}
	for {
		lengths := huffBuild(f)
		ok := true
		for _, l := range lengths {
			ok = ok && int(l) <= limit
		}
		if ok {
			return lengths
		}
		for i := range f {
			if f[i] > 0 {
				f[i] = (f[i] + 1) / 2
			}
		}
	}
}

// huffBuild gives the Huffman code length of each symbol, or 0 for a frequency of 0.
func huffBuild(f []int) []uint8 {
	// Step 1: make a leaf for each used symbol.
	type node struct{ freq, parent int }
	var nodes []node
	var leaves []int
	for s, v := range f {
		if v > 0 {
			nodes = append(nodes, node{v, -1})
			leaves = append(leaves, s)
		}
	}
	// Step 2: merge the two rarest nodes until one stays.
	order := make([]int, len(nodes))
	for i, n := range nodes {
		order[i] = n.freq<<9 | i
	}
	slices.Sort(order)
	for i := range order {
		order[i] &= 1<<9 - 1
	}
	q1, q2 := order, []int{}
	pop := func() int {
		takeLeaf := len(q2) == 0 || (len(q1) > 0 && nodes[q1[0]].freq <= nodes[q2[0]].freq)
		if takeLeaf {
			x := q1[0]
			q1 = q1[1:]
			return x
		}
		x := q2[0]
		q2 = q2[1:]
		return x
	}
	for len(q1)+len(q2) > 1 {
		a, b := pop(), pop()
		nodes = append(nodes, node{nodes[a].freq + nodes[b].freq, -1})
		nodes[a].parent, nodes[b].parent = len(nodes)-1, len(nodes)-1
		q2 = append(q2, len(nodes)-1)
	}
	// Step 3: the depth of a leaf is its length.
	out := make([]uint8, len(f))
	for i, s := range leaves {
		d := 0
		for p := nodes[i].parent; p >= 0; p = nodes[p].parent {
			d++
		}
		out[s] = uint8(d)
	}
	return out
}

// canonical gives the canonical code of each length, bit-reversed for the bitWriter.
func canonical(lengths []uint8) []uint64 {
	var count [16]int
	for _, l := range lengths {
		count[l]++
	}
	count[0] = 0
	var next [16]int
	code := 0
	for b := 1; b < 16; b++ {
		code = (code + count[b-1]) << 1
		next[b] = code
	}
	codes := make([]uint64, len(lengths))
	for s, l := range lengths {
		if l == 0 {
			continue
		}
		c := next[l]
		next[l]++
		r := uint64(0)
		for i := range l {
			r = r<<1 | uint64(c>>i&1)
		}
		codes[s] = r
	}
	return codes
}

var fixedLit, fixedDist = func() ([]uint8, []uint8) {
	l := make([]uint8, 288)
	for i := range l {
		switch {
		case i < 144:
			l[i] = 8
		case i < 256:
			l[i] = 9
		case i < 280:
			l[i] = 7
		default:
			l[i] = 8
		}
	}
	d := make([]uint8, 30)
	for i := range d {
		d[i] = 5
	}
	return l, d
}()

// clTokens gives lengths as run-length symbols (0 to 18) and their extra-bit values.
func clTokens(lengths []uint8) (syms []uint8, extra []uint8) {
	// Step 1: find each run of equal lengths.
	for i := 0; i < len(lengths); {
		v := lengths[i]
		run := 1
		for i+run < len(lengths) && lengths[i+run] == v {
			run++
		}
		i += run
		// Step 2: code a run of zeros.
		if v == 0 {
			for run >= 11 {
				r := min(run, 138)
				syms, extra = append(syms, 18), append(extra, uint8(r-11))
				run -= r
			}
			if run >= 3 {
				syms, extra = append(syms, 17), append(extra, uint8(run-3))
				run = 0
			}
		} else {
			// Step 3: code a run of one length.
			syms, extra = append(syms, v), append(extra, 0)
			run--
			for run >= 3 {
				r := min(run, 6)
				syms, extra = append(syms, 16), append(extra, uint8(r-3))
				run -= r
			}
		}
		// Step 4: write the rest as single symbols.
		for ; run > 0; run-- {
			syms, extra = append(syms, v), append(extra, 0)
		}
	}
	return syms, extra
}

// bitsCost gives the bit count of the symbols, with their extra bits, under lit and dist.
func bitsCost(lit, dist []uint8, litF, distF []int) int {
	n := 0
	for s, f := range litF {
		n += f * int(lit[s])
		if s > 256 {
			n += f * int(lenExtra[s-257])
		}
	}
	for s, f := range distF {
		n += f * (int(dist[s]) + int(distExtra[s]))
	}
	return n
}

// writeBlock writes one DEFLATE block: stored, fixed or dynamic, as the sizes select.
// final marks the last block.
func writeBlock(w *bitWriter, toks []token, raw []byte, final bool) {
	// Step 1: count the symbols.
	litF, distF := make([]int, 286), make([]int, len(distBase))
	for _, t := range toks {
		if t.length == 0 {
			litF[t.dist]++
		} else {
			litF[257+int(lenCode[t.length])]++
			distF[distCode[t.dist]]++
		}
	}
	litF[256] = 1
	// Step 2: make the dynamic Huffman codes.
	lit, dist := huffLengths(litF, 15), huffLengths(distF, 15)
	hlit, hdist := 286, len(distBase)
	for hlit > 257 && lit[hlit-1] == 0 {
		hlit--
	}
	for hdist > 1 && dist[hdist-1] == 0 {
		hdist--
	}
	// Step 3: code the code lengths.
	syms, extra := clTokens(append(append([]uint8(nil), lit[:hlit]...), dist[:hdist]...))
	clF := make([]int, 19)
	for _, s := range syms {
		clF[s]++
	}
	cl := huffLengths(clF, 7)
	hclen := 19
	for hclen > 4 && cl[clOrder[hclen-1]] == 0 {
		hclen--
	}
	// Step 4: compare the block sizes.
	dynCost := 14 + 3*hclen + bitsCost(lit, dist, litF, distF)
	for _, s := range syms {
		dynCost += int(cl[s]) + int(clExtra[s])
	}
	fixedCost := bitsCost(fixedLit, fixedDist, litF, distF)
	storedCost := (len(raw)/65535+1)*40 + len(raw)*8

	// Step 5: write the selected block type.
	finalBit := uint64(btoi(final))
	switch {
	case storedCost < fixedCost && storedCost < dynCost+3:
		for first := true; first || len(raw) > 0; first = false {
			n := min(len(raw), 65535)
			w.write(finalBit*uint64(btoi(n == len(raw))), 3)
			w.flush()
			w.out = append(w.out, byte(n), byte(n>>8), ^byte(n), ^byte(n>>8))
			w.out = append(w.out, raw[:n]...)
			raw = raw[n:]
		}
	case fixedCost <= dynCost:
		w.write(finalBit|1<<1, 3)
		writeTokens(w, toks, fixedLit, fixedDist, fixedCost)
	default:
		w.write(finalBit|2<<1, 3)
		w.write(uint64(hlit-257), 5)
		w.write(uint64(hdist-1), 5)
		w.write(uint64(hclen-4), 4)
		for _, s := range clOrder[:hclen] {
			w.write(uint64(cl[s]), 3)
		}
		clCodes := canonical(cl)
		for i, s := range syms {
			w.write(clCodes[s], uint(cl[s]))
			w.write(uint64(extra[i]), uint(clExtra[s]))
		}
		writeTokens(w, toks, lit, dist, dynCost)
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// writeTokens writes each token and then the end-of-block symbol. size is their
// count of bits.
func writeTokens(w *bitWriter, toks []token, lit, dist []uint8, size int) {
	litC, distC := canonical(lit), canonical(dist)
	// Step 1: Get the space for all tokens, and for the last write of 8 bytes.
	out, pos := slices.Grow(w.out, size/8+9), len(w.out)
	out = out[:cap(out)]
	acc, used := w.bits, w.nbits
	for _, t := range toks {
		// Step 2: Put the code and the extra bits of the token in one word.
		var v uint64
		var n uint
		if t.length == 0 {
			v, n = litC[t.dist], uint(lit[t.dist])
		} else {
			lc, dc := lenCode[t.length], distCode[t.dist]
			v, n = litC[257+int(lc)], uint(lit[257+int(lc)])
			v, n = v|uint64(t.length-lenBase[lc])<<n, n+uint(lenExtra[lc])
			v, n = v|distC[dc]<<n, n+uint(dist[dc])
			v, n = v|uint64(t.dist-distBase[dc])<<n, n+uint(distExtra[dc])
		}
		// Step 3: Write the full bytes.
		acc |= v << (used & 63)
		used += n
		binary.LittleEndian.PutUint64(out[pos:], acc)
		pos += int(used / 8)
		acc >>= used & 56
		used %= 8
	}
	w.out, w.bits, w.nbits = out[:pos], acc, used
	w.write(litC[256], uint(lit[256]))
}

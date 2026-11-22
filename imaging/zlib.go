package imaging

import (
	"hash/adler32"
	"sort"
)

// FirmwareWindowBits is the largest DEFLATE window the firmware accepts.
// uzlib is built with a 9-bit window and rejects headers that advertise more.
const FirmwareWindowBits = 9

const (
	window    = 1 << FirmwareWindowBits
	minMatch  = 3
	maxMatch  = 258
	maxChain  = 128 // zlib level 6 values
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
	// CMF: CM=8, CINFO=1 (512-byte window). FLG: FLEVEL=2, FCHECK makes it a multiple of 31.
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
	if cmf&0x0F != 8 || (cmf<<8+flg)%31 != 0 || flg&0x20 != 0 {
		return 0, false
	}
	bits = cmf>>4 + 8
	return bits, bits <= 15
}

// token is a literal (length 0, dist holds the byte) or a match.
type token struct{ length, dist uint16 }

func (t token) size() int {
	if t.length == 0 {
		return 1
	}
	return int(t.length)
}

// lz77 is a hash-chain matcher with lazy evaluation, like zlib deflate_slow.
func lz77(data []byte) []token {
	n := len(data)
	head := make([]int32, 1<<hashBits)
	for i := range head {
		head[i] = -1
	}
	prev := make([]int32, n)
	hash := func(i int) int {
		return int((uint32(data[i])<<16|uint32(data[i+1])<<8|uint32(data[i+2]))*2654435761) >> (32 - hashBits)
	}
	inserted := 0
	insertTo := func(end int) { // add positions [inserted, end) to the chains
		for ; inserted < end && inserted+minMatch <= n; inserted++ {
			h := hash(inserted)
			prev[inserted], head[h] = head[h], int32(inserted)
		}
	}
	find := func(i, prevLen int) (int, int) {
		best, bestDist := 0, 0
		if i+minMatch > n {
			return 0, 0
		}
		insertTo(i)
		limit := min(maxMatch, n-i)
		chain := maxChain
		if prevLen >= goodMatch {
			chain >>= 2
		}
		for c := head[hash(i)]; c >= 0 && i-int(c) <= window && chain > 0; c, chain = prev[c], chain-1 {
			j := int(c)
			if data[j+best] != data[i+best] {
				continue
			}
			l := 0
			for l < limit && data[j+l] == data[i+l] {
				l++
			}
			if l > best {
				best, bestDist = l, i-j
				if l >= niceMatch || l == limit {
					break
				}
			}
		}
		if best < minMatch {
			return 0, 0
		}
		return best, bestDist
	}
	var toks []token
	i := 0
	for i < n {
		l, d := find(i, 0)
		// Lazy step: a longer match at i+1 wins over this one.
		for l > 0 && l < lazyLimit && i+1 < n {
			l2, d2 := find(i+1, l)
			if l2 <= l {
				break
			}
			toks = append(toks, token{0, uint16(data[i])})
			i++
			l, d = l2, d2
		}
		if l == 0 {
			toks = append(toks, token{0, uint16(data[i])})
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

func (w *bitWriter) write(v uint32, n uint) {
	w.bits |= uint64(v) << w.nbits
	w.nbits += n
	for w.nbits >= 8 {
		w.out = append(w.out, byte(w.bits))
		w.bits >>= 8
		w.nbits -= 8
	}
}

func (w *bitWriter) flush() {
	if w.nbits > 0 {
		w.out = append(w.out, byte(w.bits))
	}
	w.bits, w.nbits = 0, 0
}

var (
	lenBase  = [29]uint16{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
	lenExtra = [29]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
	// Distance codes 0..17 cover distances up to 512.
	distBase  = [18]uint16{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385}
	distExtra = [18]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7}
	clOrder   = [19]int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
	clExtra   = [19]uint8{16: 2, 17: 3, 18: 7}
)

func lenCode(l uint16) int {
	c := sort.Search(29, func(i int) bool { return lenBase[i] > l }) - 1
	return c
}

func distCode(d uint16) int {
	return sort.Search(18, func(i int) bool { return distBase[i] > d }) - 1
}

// huffLengths returns code lengths of at most limit bits. It keeps at least
// two codes so that every tree is complete.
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
		for i := range f { // flatten the distribution and try again
			if f[i] > 0 {
				f[i] = (f[i] + 1) / 2
			}
		}
	}
}

// huffBuild is plain Huffman code length construction.
func huffBuild(f []int) []uint8 {
	type node struct{ freq, parent int }
	var nodes []node
	var leaves []int // node index to symbol
	for s, v := range f {
		if v > 0 {
			nodes = append(nodes, node{v, -1})
			leaves = append(leaves, s)
		}
	}
	order := make([]int, len(nodes))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return nodes[order[a]].freq < nodes[order[b]].freq })
	// Two queues: sorted leaves and internal nodes (created in freq order).
	q1, q2 := order, []int{}
	pop := func() int {
		if len(q2) == 0 || (len(q1) > 0 && nodes[q1[0]].freq <= nodes[q2[0]].freq) {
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

// canonical returns bit-reversed canonical codes for the lengths.
func canonical(lengths []uint8) []uint32 {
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
	codes := make([]uint32, len(lengths))
	for s, l := range lengths {
		if l == 0 {
			continue
		}
		c := next[l]
		next[l]++
		r := uint32(0)
		for i := uint8(0); i < l; i++ {
			r = r<<1 | uint32(c>>i&1)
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

// clTokens run-length encodes code lengths with symbols 16, 17 and 18.
func clTokens(lengths []uint8) (syms []uint8, extra []uint8) {
	for i := 0; i < len(lengths); {
		v := lengths[i]
		run := 1
		for i+run < len(lengths) && lengths[i+run] == v {
			run++
		}
		i += run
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
			syms, extra = append(syms, v), append(extra, 0)
			run--
			for run >= 3 {
				r := min(run, 6)
				syms, extra = append(syms, 16), append(extra, uint8(r-3))
				run -= r
			}
		}
		for ; run > 0; run-- {
			syms, extra = append(syms, v), append(extra, 0)
		}
	}
	return syms, extra
}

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

// writeBlock writes toks as the cheapest of a stored, fixed or dynamic block.
func writeBlock(w *bitWriter, toks []token, raw []byte, final bool) {
	litF, distF := make([]int, 286), make([]int, len(distBase))
	for _, t := range toks {
		if t.length == 0 {
			litF[t.dist]++
		} else {
			litF[257+lenCode(t.length)]++
			distF[distCode(t.dist)]++
		}
	}
	litF[256] = 1
	lit, dist := huffLengths(litF, 15), huffLengths(distF, 15)
	hlit, hdist := 286, len(distBase)
	for hlit > 257 && lit[hlit-1] == 0 {
		hlit--
	}
	for hdist > 1 && dist[hdist-1] == 0 {
		hdist--
	}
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
	dynCost := 14 + 3*hclen + bitsCost(lit, dist, litF, distF)
	for _, s := range syms {
		dynCost += int(cl[s]) + int(clExtra[s])
	}
	fixedCost := bitsCost(fixedLit, fixedDist, litF, distF)
	storedCost := (len(raw)/65535+1)*40 + len(raw)*8

	finalBit := uint32(btoi(final))
	switch {
	case storedCost < fixedCost && storedCost < dynCost+3:
		for first := true; first || len(raw) > 0; first = false {
			n := min(len(raw), 65535)
			w.write(finalBit*uint32(btoi(n == len(raw))), 3) // BTYPE 00
			w.flush()
			w.out = append(w.out, byte(n), byte(n>>8), ^byte(n), ^byte(n>>8))
			w.out = append(w.out, raw[:n]...)
			raw = raw[n:]
		}
	case fixedCost <= dynCost:
		w.write(finalBit|1<<1, 3)
		writeTokens(w, toks, fixedLit, fixedDist)
	default:
		w.write(finalBit|2<<1, 3)
		w.write(uint32(hlit-257), 5)
		w.write(uint32(hdist-1), 5)
		w.write(uint32(hclen-4), 4)
		for _, s := range clOrder[:hclen] {
			w.write(uint32(cl[s]), 3)
		}
		clCodes := canonical(cl)
		for i, s := range syms {
			w.write(clCodes[s], uint(cl[s]))
			w.write(uint32(extra[i]), uint(clExtra[s]))
		}
		writeTokens(w, toks, lit, dist)
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func writeTokens(w *bitWriter, toks []token, lit, dist []uint8) {
	litC, distC := canonical(lit), canonical(dist)
	for _, t := range toks {
		if t.length == 0 {
			w.write(litC[t.dist], uint(lit[t.dist]))
			continue
		}
		lc := lenCode(t.length)
		w.write(litC[257+lc], uint(lit[257+lc]))
		w.write(uint32(t.length-lenBase[lc]), uint(lenExtra[lc]))
		dc := distCode(t.dist)
		w.write(distC[dc], uint(dist[dc]))
		w.write(uint32(t.dist-distBase[dc]), uint(distExtra[dc]))
	}
	w.write(litC[256], uint(lit[256]))
}

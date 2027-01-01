package fastpng

import (
	"encoding/binary"
	"math/bits"
	"sync"
)

const (
	window   = 32 << 10
	maxBatch = 192 << 10
	minBatch = 64 << 10
	inSize   = 8 << 10
	inPad    = 64
	inMargin = 64
	outPad   = 576
	slack    = 8
	parts    = 3
	maxLen   = 15
	litSize  = 8192
	distSize = 2048

	litWidth  = 12
	litMask   = 1<<litWidth - 1
	distWidth = 9
	distMask  = 1<<distWidth - 1
	codeWidth = 7
	codeMask  = 1<<codeWidth - 1
)

const (
	sizeBits  = 63
	literals  = 3 << 6
	oneLit    = 1 << 6
	baseShift = 14
	link      = 1 << 31
	end       = 1 << 30
	bad       = 1 << 29
)

var (
	litValues  = makeLitValues()
	distValues = makeDistValues()
	fixedLens  = makeFixedLens()
	codeOrder  = [19]uint8{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
	codeRepeat = [32]uint8{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 3, 3, 11}
	codeValues = makeCodeValues()
)

// step gives the base and the number of extra bits of value i, when each group
// of g values has one extra bit more than the group before.
func step(i, g uint32) (base, extra uint32) {
	if i < 2*g {
		return i, 0
	}
	extra = i/g - 1
	return (g + i%g) << extra, extra
}

func makeLitValues() (v [288]uint32) {
	for s := range uint32(256) {
		v[s] = oneLit | s<<8
	}
	v[256] = end
	for s := range uint32(28) {
		base, extra := step(s, 4)
		v[257+s] = (base+3)<<baseShift | extra
	}
	v[285], v[286], v[287] = 258<<baseShift, bad, bad
	return v
}

func makeDistValues() (v [32]uint32) {
	for s := range uint32(30) {
		base, extra := step(s, 2)
		v[s] = (base+1)<<baseShift | extra
	}
	v[30], v[31] = bad, bad
	return v
}

func makeCodeValues() (v [19]uint32) {
	for s := range v {
		v[s] = uint32(s) << baseShift
	}
	v[16] |= 2
	v[17] |= 3
	v[18] |= 7
	return v
}

func makeFixedLens() (v [288 + 32]uint8) {
	for s := range v {
		switch {
		case s < 144:
			v[s] = 8
		case s < 256:
			v[s] = 9
		case s < 280:
			v[s] = 7
		case s < 288:
			v[s] = 8
		default:
			v[s] = 5
		}
	}
	return v
}

type reader struct {
	chunks     [][]byte
	next       int
	off, base  uint
	pos, inLim uint
	inEnd      uint
	bits       uint64
	nb         uint
	codes      codes
	fixed      bool
	lit        [litSize]uint32
	dist       [distSize]uint32
	lens       [286 + 30]uint8
	in         [inSize + inPad]byte
}

type decoder struct {
	*reader
	w, outLim  uint
	size, left uint
	sum        uint32
	*part
	rows        rows
	full, empty chan *part
	crew        crew
}

type part struct {
	r, seen, end uint
	out          []byte
}

// newPart gives an empty part. Its output has room for the last step of symbols
// after outLim.
func (d *decoder) newPart() *part { return &part{out: make([]byte, d.outLim+outPad)} }

// decodeMore reads the blocks here, and makes the rows in a second goroutine. The
// other threads read blocks of a large picture before their turn. It gives false for
// each fault, when all are done.
func (d *decoder) decodeMore(h *header, threads int) bool {
	d.full, d.empty = make(chan *part, parts), make(chan *part, parts)
	failed, over := false, make(chan struct{})
	var wg sync.WaitGroup
	// Step 1: the threads that only help
	for range threads - 2 {
		wg.Go(func() { help(&d.crew, &reader{chunks: d.chunks}, over) })
	}
	// Step 2: the rows
	wg.Go(func() {
		for range parts - 1 {
			d.empty <- d.newPart()
		}
		d.rows = h.blank()
		var r *reader
		if threads > 2 {
			r = &reader{chunks: d.chunks}
		}
		for p := help(&d.crew, r, d.full); p != nil; p = help(&d.crew, r, d.full) {
			failed = failed || !d.rows.write(p)
			d.empty <- p
		}
	})
	// Step 3: the blocks
	ok := func() bool {
		defer wg.Wait()
		defer close(over)
		defer close(d.full)
		return d.blocks()
	}()
	return ok && !failed
}

// blocks reads the zlib stream and hands each full part to the rows.
func (d *decoder) blocks() bool {
	// Step 1: the header of zlib
	d.fill()
	d.refill()
	head := uint32(d.take(16))
	noPreset := head&0x208f == 0x0008
	if !noPreset || (head&0xff<<8|head>>8)%31 != 0 {
		return false
	}
	// Step 2: the blocks
	d.crew.pass(d.reader, d.at())
	for last := false; !last; {
		if b := d.crew.ahead(d.reader); b != nil {
			if last = b.last; !d.apply(b) {
				return false
			}
			continue
		}
		if !d.ready() {
			return false
		}
		d.refill()
		last = d.take(1) == 1
		if !d.block(d.take(2)) {
			return false
		}
		d.crew.pass(d.reader, d.at())
	}
	// Step 3: the end of the rows and of the file
	d.align()
	if !d.ready() || !d.flush() {
		return false
	}
	d.refill()
	d.sum = bits.ReverseBytes32(uint32(d.take(32)))
	return d.left == 0 && d.ended()
}

// flush hands the part to the rows, and starts the next one with the window and
// the row that is not whole. It gives false for a fault and for too many bytes.
func (d *decoder) flush() bool {
	p := d.part
	p.end = d.w
	whole := min(d.left, (p.end-p.r)/d.size)
	done := p.r + whole*d.size
	d.left -= whole
	tooLong := d.left == 0 && p.end > done
	if tooLong || !d.hand(p) {
		return false
	}
	keep := min(done, max(p.end, window)-window)
	d.w = uint(copy(d.out, p.out[keep:p.end]))
	d.r, d.seen = done-keep, d.w
	return true
}

// hand gives p to the rows. It gives false for a fault of the rows, but the
// other goroutine keeps its faults until the end.
func (d *decoder) hand(p *part) bool {
	if d.full == nil {
		return d.rows.write(p)
	}
	d.full <- p
	d.part = <-d.empty
	return true
}

// fill moves the input that is left to the start of in and adds more. Zeros
// follow the last byte. The whole bytes in bits go back to the input first, so
// that align finds them after the move.
func (r *reader) fill() {
	r.pos -= r.nb >> 3
	r.nb &= 7
	r.bits &= 1<<r.nb - 1
	n := uint(copy(r.in[:], r.in[r.pos:r.inEnd]))
	r.base += r.pos
	r.pos = 0
	for n < inSize && r.next < len(r.chunks) {
		k := uint(copy(r.in[n:inSize], r.chunks[r.next][r.off:]))
		n, r.off = n+k, r.off+k
		if r.off == uint(len(r.chunks[r.next])) {
			r.next, r.off = r.next+1, 0
		}
	}
	r.inEnd, r.inLim = n, n-inMargin
	if r.next == len(r.chunks) {
		clear(r.in[n:])
		r.inLim = n + 8
	}
}

// more gets input when it is short. It gives false at the end of the input.
func (r *reader) more() bool {
	if r.pos > r.inLim {
		if r.next == len(r.chunks) {
			return false
		}
		r.fill()
	}
	return true
}

// ready makes room in out and gets input when one of them is short. It gives
// false when the input is at its end or the rows have a fault.
func (d *decoder) ready() bool {
	return d.more() && (d.w <= d.outLim || d.flush())
}

// ended tells if the steps took the whole input, and no byte after it.
func (r *reader) ended() bool {
	return r.next == len(r.chunks) && r.pos == r.inEnd+r.nb>>3
}

// refill makes at least 56 bits ready.
func (r *reader) refill() {
	r.pos, r.bits, r.nb = refill(&r.in, r.pos, r.bits, r.nb)
}

// take gives the next n bits.
func (r *reader) take(n uint) uint64 {
	v := r.bits & (1<<(n&63) - 1)
	r.bits >>= n & 63
	r.nb -= n
	return v
}

// align drops the bits up to the next byte, and the bits that refill has above
// its count.
func (r *reader) align() {
	r.take(r.nb & 7)
	r.pos -= r.nb >> 3
	r.bits, r.nb = 0, 0
}

// block reads one block of a deflate stream after its 3 head bits.
func (d *decoder) block(kind uint64) bool {
	ok := false
	switch kind {
	case 0:
		return d.stored()
	case 1:
		ok = d.fixed || d.tables(fixedLens[:288], fixedLens[288:])
		d.fixed = ok
	case 2:
		ok = d.dynamic()
	}
	return ok && d.codesToEnd() == end
}

// codesToEnd reads the codes of a block up to its end. It gives end, or another value
// for a fault.
func (d *decoder) codesToEnd() (stop uint32) {
	for stop == 0 && d.ready() {
		stop = d.symbols()
	}
	return stop
}

// tables makes the tables of a block from its code lengths.
func (r *reader) tables(lit, dist []uint8) bool {
	return r.codes.table(r.lit[:], litWidth, lit, litValues[:]) &&
		r.codes.table(r.dist[:], distWidth, dist, distValues[:])
}

// stored copies a block without compression. Each step fills out above outLim at
// most by one byte, so that ready then makes room.
func (d *decoder) stored() bool {
	d.align()
	d.refill()
	n := uint(d.take(16))
	if uint(d.take(16)) != n^0xffff {
		return false
	}
	d.align()
	for n > 0 {
		if !d.ready() || d.pos >= d.inEnd {
			return false
		}
		k := uint(copy(d.out[d.w:min(d.w+n, d.outLim+1)], d.in[d.pos:d.inEnd]))
		d.pos, d.w, n = d.pos+k, d.w+k, n-k
	}
	return true
}

// dynamic reads the head of a block and makes its tables.
func (r *reader) dynamic() bool {
	r.fixed = false
	nlit, ndist, ncode := int(r.take(5))+257, int(r.take(5))+1, int(r.take(4))+4
	if nlit > 286 || ndist > 30 {
		return false
	}
	var lens [19]uint8
	for _, s := range codeOrder[:ncode] {
		r.refill()
		lens[s] = uint8(r.take(3))
	}
	if !r.codes.table(r.dist[:], codeWidth, lens[:], codeValues[:]) || !r.lengths(nlit+ndist) {
		return false
	}
	return r.tables(r.lens[:nlit], r.lens[nlit:nlit+ndist])
}

// lengths reads n code lengths, some of them repeated, with the table in dist.
func (r *reader) lengths(n int) bool {
	last := uint8(0)
	for i := 0; i < n; {
		if !r.more() {
			return false
		}
		r.refill()
		e := r.dist[r.bits&codeMask]
		s := uint8(e>>baseShift) % 32
		to := i + int(codeRepeat[s]) + int(r.extra(e))
		nothingBefore := s == 16 && i == 0
		unusable := e >= bad || nothingBefore || to > n
		if unusable {
			return false
		}
		if s < 16 {
			last = s
		} else if s > 16 {
			last = 0
		}
		for ; i < to; i++ {
			r.lens[i] = last
		}
	}
	return true
}

// extra takes the code of e and gives the value of the extra bits after it.
func (r *reader) extra(e uint32) uint64 {
	return r.take(uint(e&sizeBits)) >> (e >> 8 & 15)
}

// refill makes at least 56 bits ready in b. nb counts them modulo 64.
func refill(in *[inSize + inPad]byte, pos uint, b uint64, nb uint) (uint, uint64, uint) {
	b |= binary.LittleEndian.Uint64(in[pos:pos+8]) << (nb & 63)
	return pos + ^nb>>3&7, b, nb | 56
}

// put writes the literals of e, and gives the place, the bits and their count
// after them.
func put(out []byte, e uint32, w uint, b uint64, nb uint) (uint, uint64, uint) {
	b >>= e & sizeBits
	nb -= uint(e)
	binary.LittleEndian.PutUint32(out[w:w+4], bits.RotateLeft32(e, -8))
	return w + uint(e>>6&3), b, nb
}

// second gives the entry of a code that is longer than width bits. Other
// entries stay as they are.
func second[T [litSize]uint32 | [distSize]uint32](t *T, e uint32, b uint64, width uint) uint32 {
	if e >= link {
		rest := b >> width & (1<<(maxLen-width) - 1)
		e = (*t)[(uint64(e>>baseShift)+rest)%uint64(len(*t))]
	}
	return e
}

// value gives the length or the distance of e with its extra bits from b.
func value(e uint32, b uint64) uint {
	return uint(e>>baseShift) + uint(b&(1<<(e&sizeBits)-1)>>(e>>8&sizeBits))
}

// plainSymbols reads literals and matches until out is full or the input is short,
// and then gives 0. At the end of the block it gives end, at a fault bad.
func (d *decoder) plainSymbols() uint32 {
	in, out, lit, dist := &d.in, d.out, &d.lit, &d.dist
	pos, w, b, nb := d.pos, d.w, d.bits, d.nb
	inLim, outLim := min(d.inLim, inSize+8), d.outLim
	pos, b, nb = refill(in, pos, b, nb)
	e, stop := lit[b&litMask], uint32(0)
	for pos <= inLim && w <= outLim {
		// Step 1: up to three entries of literals. Number 3 can have a long code
		if e&literals != 0 {
			w, b, nb = put(out, e, w, b, nb)
			if e = lit[b&litMask]; e&literals != 0 {
				w, b, nb = put(out, e, w, b, nb)
				e = lit[b&litMask]
			}
		}
		e = second(lit, e, b, litWidth)
		if e&literals != 0 {
			w, b, nb = put(out, e, w, b, nb)
			e = lit[b&litMask]
			pos, b, nb = refill(in, pos, b, nb)
			continue
		}
		// Step 2: the length, or the end
		size := value(e, b)
		b, nb = b>>(e&sizeBits), nb-uint(e)
		if e >= bad {
			stop = e & (end | bad)
			break
		}
		// Step 3: the distance
		e = dist[b&distMask]
		pos, b, nb = refill(in, pos, b, nb)
		e = second(dist, e, b, distWidth)
		back := value(e, b)
		b, nb = b>>(e&sizeBits), nb-uint(e)
		if e >= bad || back > w {
			stop = bad
			break
		}
		// Step 4: the next entry, and then the copy
		e = lit[b&litMask]
		pos, b, nb = refill(in, pos, b, nb)
		w = match(out, w, back, size)
	}
	d.pos, d.w, d.bits, d.nb = pos, w, b, nb&63
	return stop
}

// match copies size bytes from back bytes before w, and gives the place after
// them. It can write up to 31 bytes more.
func match(out []byte, w, back, size uint) uint {
	stop, from := w+size, w-back
	for ; back < 8; back *= 2 {
		binary.LittleEndian.PutUint64(out[w:w+8], binary.LittleEndian.Uint64(out[from:from+8]))
		w += back
	}
	for {
		dst, src := (*[24]byte)(out[w:w+24]), (*[24]byte)(out[from:from+24])
		binary.LittleEndian.PutUint64(dst[:8], binary.LittleEndian.Uint64(src[:8]))
		binary.LittleEndian.PutUint64(dst[8:16], binary.LittleEndian.Uint64(src[8:16]))
		binary.LittleEndian.PutUint64(dst[16:], binary.LittleEndian.Uint64(src[16:]))
		if w, from = w+24, from+24; w >= stop {
			return stop
		}
	}
}

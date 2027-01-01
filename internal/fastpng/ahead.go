package fastpng

import (
	"encoding/binary"
	"sync"
)

const (
	maxThreads = 4
	maxLists   = 8
	listPad    = 2 << 10
	maxRun     = 255
	minJump    = 8 << 10
	trust      = 32
	breakCost  = 4
)

type place struct {
	bit, start uint
	chunk      int
}

type block struct {
	list         []byte
	lits, run    uint
	matches      uint
	litAt, matAt uint
	from, to     uint
	turn         int
	found, last  bool
	stop         uint32
	done         chan *block
}

type crew struct {
	room   uint
	free   chan *block
	queue  chan *block
	mu     sync.Mutex
	turn   int
	going  bool
	next   place
	size   uint
	now    place
	before uint
	score  int
}

// start makes n empty blocks. A list has the given room.
func (c *crew) start(n int, room uint) {
	c.room, c.score = room, trust
	c.free, c.queue = make(chan *block, n), make(chan *block, n)
	for range n {
		c.free <- nil
	}
}

// help waits for a value of ch. Until then it reads blocks before their turn with r.
func help[T any](c *crew, r *reader, ch <-chan T) T {
	for {
		select {
		case v := <-ch:
			return v
		default:
		}
		select {
		case v := <-ch:
			return v
		case b := <-c.free:
			c.step(r, b)
		}
	}
}

// step reads the next block into b. Only the search for its end is under the lock.
func (c *crew) step(r *reader, b *block) {
	if b == nil {
		b = &block{list: make([]byte, c.room), done: make(chan *block, 1)}
	}
	c.mu.Lock()
	b.turn = c.turn
	b.found = c.going && c.claim(r, b)
	c.going = c.going && b.found
	c.queue <- b
	c.mu.Unlock()
	if b.found && b.to == 0 {
		r.read(b)
	}
	b.done <- b
}

// claim reads the head of the next block. Then it finds the end of the block from a
// guess: the codes after a wrong start soon agree with the true ones.
func (c *crew) claim(r *reader, b *block) bool {
	// Step 1: the head
	b.from, b.to, b.stop = c.next.bit, 0, 0
	r.seek(c.next)
	if !r.more() {
		return false
	}
	r.refill()
	b.last = r.take(1) == 1
	if r.take(2) != 2 || !r.dynamic() {
		return false
	}
	// Step 2: without a size to guess with, the whole block
	codes, size := c.next.to(r.chunks, r.at()), c.size
	if size < minJump || b.last {
		r.read(b)
		c.end(r, b, codes)
		return true
	}
	// Step 3: the end, and then back to the first code
	r.seek(codes.to(r.chunks, codes.bit+size-size*3/32))
	for b.clear(); b.stop == 0 && r.at() < codes.bit+size*5/4 && r.more(); b.clear() {
		b.stop = r.list(b)
	}
	c.end(r, b, codes)
	r.seek(codes)
	return true
}

// end sets the place of the next block after the end of b.
func (c *crew) end(r *reader, b *block, codes place) {
	c.going = b.stop == end && !b.last
	c.next = codes.to(r.chunks, r.at())
	c.size = r.at() - codes.bit
}

// ahead gives the block at the place of the decoder, when it was read before its turn.
// Else it gives nil and r goes to that place.
func (c *crew) ahead(r *reader) *block {
	if c.free == nil {
		return nil
	}
	for fresh := false; c.score > 0; {
		// Step 1: the next block of the queue
		b := help(c, r, help(c, r, c.queue).done)
		right := b.turn == c.turn && b.found && b.from == c.now.bit
		if right {
			c.score++
			return b
		}
		old := b.turn != c.turn
		c.free <- b
		if old {
			continue
		}
		// Step 2: a new search from this place, one time
		c.score -= breakCost
		if fresh {
			break
		}
		fresh = true
		c.again()
	}
	if r.at() != c.now.bit {
		r.seek(c.now)
	}
	return nil
}

// again starts the search at the place of the decoder.
func (c *crew) again() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.turn++
	c.going, c.next, c.size = true, c.now, c.before
}

// pass moves the place of the decoder after a block.
func (c *crew) pass(r *reader, bit uint) {
	c.before = bit - c.now.bit
	c.now = c.now.to(r.chunks, bit)
}

// to gives the place of a bit that is not before p.
func (p place) to(chunks [][]byte, bit uint) place {
	p.bit = bit
	for p.chunk < len(chunks) && bit/8-p.start >= uint(len(chunks[p.chunk])) {
		p.start += uint(len(chunks[p.chunk]))
		p.chunk++
	}
	return p
}

// at gives the number of the next bit in the stream.
func (r *reader) at() uint { return 8*(r.base+r.pos) - r.nb }

// seek goes to p.
func (r *reader) seek(p place) {
	r.base, r.next, r.off = p.bit/8, p.chunk, p.bit/8-p.start
	r.pos, r.inEnd, r.bits, r.nb = 0, 0, 0, 0
	r.fill()
	r.refill()
	r.take(p.bit % 8)
}

// read fills the list of b from the codes at r: literals from its start, and matches
// from its end. It stops at the end of the block, at a fault, and when the list is full.
func (r *reader) read(b *block) {
	b.clear()
	for b.stop = 0; b.stop == 0 && b.lits+listPad <= b.matches && r.more(); {
		b.stop = r.list(b)
	}
	b.to = r.at()
	for b.run < b.lits {
		b.match(0, 3)
	}
}

// clear makes the list empty.
func (b *block) clear() {
	n := uint(len(b.list))
	b.lits, b.run, b.litAt, b.matches, b.matAt = 0, 0, 0, n, n
}

// match adds a match to the list, after the literals since the last one. Back is 0
// when no match follows the literals.
func (b *block) match(back, size uint) {
	for more := true; more; {
		run, v := b.lits-b.run, back|(size-3)<<16
		if more = run > maxRun; more {
			run, v = maxRun, 0
		}
		b.matches -= 4
		binary.LittleEndian.PutUint32(b.list[b.matches:], uint32(run<<24|v))
		b.run += run
	}
}

// plainList is plainSymbols for the list of a block.
func (r *reader) plainList(b *block) uint32 {
	in, lit, dist := &r.in, &r.lit, &r.dist
	pos, w, bits, nb := r.pos, b.lits, r.bits, r.nb
	inLim := min(r.inLim, inSize+8)
	pos, bits, nb = refill(in, pos, bits, nb)
	e, stop := lit[bits&litMask], uint32(0)
	for pos <= inLim && w+listPad <= b.matches {
		// Step 1: an entry of literals
		e = second(lit, e, bits, litWidth)
		if e&literals != 0 {
			w, bits, nb = put(b.list, e, w, bits, nb)
			e = lit[bits&litMask]
			pos, bits, nb = refill(in, pos, bits, nb)
			continue
		}
		// Step 2: the length, or the end
		size := value(e, bits)
		bits, nb = bits>>(e&sizeBits), nb-uint(e)
		if e >= bad {
			stop = e & (end | bad)
			break
		}
		// Step 3: the distance
		e = second(dist, dist[bits&distMask], bits, distWidth)
		back := value(e, bits)
		bits, nb = bits>>(e&sizeBits), nb-uint(e)
		if e >= bad {
			stop = bad
			break
		}
		b.lits = w
		b.match(back, size)
		e = lit[bits&litMask]
		pos, bits, nb = refill(in, pos, bits, nb)
	}
	r.pos, r.bits, r.nb, b.lits = pos, bits, nb&63, w
	return stop
}

// apply writes b to the output, and then the rest of a block that did not fit in its
// list.
func (d *decoder) apply(b *block) bool {
	// Step 1: the list
	for b.matAt > b.matches {
		if d.w > d.outLim && !d.flush() {
			return false
		}
		if d.w = b.copy(d.out[:d.outLim+outPad], d.w, d.outLim); d.w == 0 {
			return false
		}
	}
	// Step 2: the rest, with the tables of the head
	c, stop := &d.crew, b.stop
	if stop == 0 {
		d.seek(c.now)
		d.take(3)
		d.dynamic()
		d.seek(c.now.to(d.chunks, b.to))
		stop = d.codesToEnd()
		b.to = d.at()
	}
	// Step 3: the place of the next block
	c.pass(d.reader, b.to)
	if b.last {
		d.seek(c.now)
	}
	c.free <- b
	return stop == end
}

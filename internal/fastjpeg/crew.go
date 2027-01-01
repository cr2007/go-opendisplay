package fastjpeg

import "sync"

type state int

const (
	free state = iota
	busy
	guessed
	joined
)

type crew struct {
	*scan
	count      int
	mu         sync.Mutex
	change     sync.Cond
	parts      []*part
	next, turn int
	at         mark
}

// onThreads runs f on n threads and waits for them.
func onThreads(n int, f func()) {
	if n == 1 {
		f()
		return
	}
	var wg sync.WaitGroup
	for range n {
		wg.Go(f)
	}
	wg.Wait()
}

// together reads one interval in count parts. Each thread reads a part from a guess of its
// first unit, because the codes soon agree with the true ones. Then the parts join in
// their order, and the threads store the samples.
func (s *scan) together(threads, count, room int) bool {
	c := &crew{scan: s, count: count}
	c.change.L = &c.mu
	for range threads + 1 {
		c.parts = append(c.parts, s.newPart(room))
	}
	onThreads(threads, c.work)
	return c.at.unit == s.total && -8 < c.at.bit && c.at.bit <= 0
}

// work reads and stores parts until none is left.
func (c *crew) work() {
	for p := c.take(nil); p != nil; p = c.take(p) {
		if p.good > 0 {
			p.paint()
			continue
		}
		p.load(c.cut(p.number), c.cut(p.number+1), c.ends[0])
		p.look()
	}
}

// cut gives the first byte of a part. It does not split 0xff and its zero byte.
func (c *crew) cut(number int) int {
	at := int(int64(number) * int64(c.ends[0]) / int64(c.count))
	if at > 0 && c.data[at-1] == 0xff {
		at++
	}
	return at
}

// take gives back the part last and gives the next one: a joined part, or a free part
// for the next data. It gives nil at the end and after a fault.
func (c *crew) take(last *part) *part {
	c.mu.Lock()
	defer c.mu.Unlock()
	if last != nil {
		last.state = guessed
		if last.good > 0 {
			last.state, last.good = free, 0
		}
		c.join()
		c.change.Broadcast()
	}
	for {
		if c.at.unit < 0 {
			return nil
		}
		if p := c.find(last, joined); p != nil {
			p.state = busy
			return p
		}
		if c.next == c.count {
			return nil
		}
		if p := c.find(last, free); p != nil {
			p.state, p.number = busy, c.next
			c.next++
			return p
		}
		c.change.Wait()
	}
}

// join joins the parts that are next, until a part is not ready or has a fault.
func (c *crew) join() {
	for i := 0; i < len(c.parts) && c.at.unit >= 0; i++ {
		p := c.parts[i]
		if p.state != guessed || p.number != c.turn {
			continue
		}
		c.at = p.join(c.at)
		c.turn++
		p.state = free
		if p.good > 0 {
			p.state = joined
		}
		i = -1
	}
}

// find gives a part with the state, last before the others, or nil.
func (c *crew) find(last *part, want state) *part {
	if last != nil && last.state == want {
		return last
	}
	for _, p := range c.parts {
		if p.state == want {
			return p
		}
	}
	return nil
}

// look reads the units of the part as if one starts at its first bit. After a fault, or
// too many units, it starts again at the next byte. Units that have no room count too.
func (p *part) look() {
	p.start(mark{})
	p.guess = append(p.guess[:0], p.mark(0))
	for p.bit() < 8*p.size {
		at := (len(p.guess) - 1) * len(p.slots)
		if len(p.guess) > 4*len(p.blocks) || !p.keep(at) {
			clear(p.blocks[:min(len(p.blocks), at+len(p.slots))])
			p.one = [64]int32{}
			p.start(mark{bit: p.bit()/8*8 + 8})
			p.guess = p.guess[:0]
		}
		p.guess = append(p.guess, p.mark(0))
	}
}

// keep reads the blocks of a unit into the places from at, when they exist.
func (p *part) keep(at int) bool {
	for i, s := range p.slots {
		b, stored := &p.one, at < len(p.blocks)
		if stored {
			b = &p.blocks[at+i]
		}
		end := p.block(&p.comps[s.comp], b)
		if end > 64 {
			return false
		}
		if stored {
			p.ends[at+i] = uint8(end)
		} else {
			p.one = [64]int32{}
		}
	}
	return true
}

// join reads the true units from at until they agree with the guess. It gives the start
// of the next part.
func (p *part) join(at mark) mark {
	at = p.follow(at, p.total)
	p.from = at
	p.good = max(0, min(len(p.guess)-1-p.first, p.total-at.unit))
	clear(p.blocks[:min(len(p.blocks), p.first*len(p.slots))])
	if p.good > 0 {
		at = p.right(p.first + p.good)
	}
	at.bit -= 8 * p.size
	return at
}

// right gives the mark of a unit of the guess with its true number and coefficients.
func (p *part) right(i int) mark {
	at, first := p.guess[i], &p.guess[p.first]
	at.unit = p.from.unit + i - p.first
	for c := range p.comps {
		at.pred[c] += p.from.pred[c] - first.pred[c]
	}
	return at
}

// paint stores the samples of the good units. It reads a unit without room again.
func (p *part) paint() {
	// Step 1: Find the difference between the first coefficients and the true ones.
	var add [3]int32
	for c := range p.comps {
		add[c] = (p.from.pred[c] - p.guess[p.first].pred[c]) * int32(p.comps[c].scale[1]>>8)
	}
	// Step 2: Store the units that have room.
	n := len(p.slots)
	i, end := p.first, p.first+p.good
	for ; i < min(end, len(p.blocks)/n); i++ {
		unit := p.from.unit + i - p.first
		x, y := unit%p.cols, unit/p.cols
		for j, s := range p.slots {
			c, b := &p.comps[s.comp], &p.blocks[i*n+j]
			b[0] += add[s.comp]
			c.store(b, int(p.ends[i*n+j]), 8*(y*c.v*c.stride+x*c.h)+s.at)
		}
	}
	// Step 3: Read the others again.
	if i == end {
		return
	}
	p.start(p.right(i))
	for ; i < end; i++ {
		p.unit(p.from.unit + i - p.first)
	}
}

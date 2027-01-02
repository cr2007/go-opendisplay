package fastjpeg

import (
	"bytes"
	"image"
	"sync/atomic"

	"github.com/cr2007/go-opendisplay/internal/par"
)

const (
	maxThreads = 4
	partBlocks = 384
	padding    = 16 + 6*64*4
)

type slot struct{ comp, at int }

type mark struct {
	unit, bit int
	pred      [3]int32
}

type scan struct {
	comps       []component
	slots       []slot
	cols, total int
	data        []byte
	every       int
	ends        []int
	next        atomic.Int64
	fault       atomic.Bool
}

type part struct {
	one [64]int32
	*scan
	reader
	comps       []component
	blocks      [][64]int32
	ends        []uint8
	guess       []mark
	from        mark
	first, good int
	number      int
	state       state
}

// scan reads the blocks of the picture from file, which starts after the header
// of the scan. It refuses a file whose count of bits does not fit in 32 bits.
func (d *decoder) scan(file []byte) (image.Image, bool) {
	// Step 1: Refuse a picture with more blocks than the file can hold, at 2 bits each.
	y := &d.comps[0]
	cols, rows := (d.w+8*y.h-1)/(8*y.h), (d.h+8*y.v-1)/(8*y.v)
	total := cols * rows
	blocks := total * (y.h*y.v + len(d.comps) - 1)
	tooLarge := blocks > maxBlocks || blocks/4 > len(file) || len(file) > maxBytes
	if tooLarge {
		return nil, false
	}
	// Step 2: Find the restart intervals.
	every := d.restart
	if every == 0 {
		every = total
	}
	ends, ok := intervals(file, (total+every-1)/every)
	if !ok {
		return nil, false
	}
	count := blocks / d.partBlocks
	d.lookups(count > 1)
	// Step 3: Read one long interval together, or each thread its own intervals.
	img := d.picture(cols, rows)
	s := &scan{comps: d.comps, cols: cols, total: total, data: file, every: every, ends: ends}
	for i, c := range d.comps {
		for j := range c.h * c.v {
			s.slots = append(s.slots, slot{i, 8 * (j/c.h*c.stride + j%c.h)})
		}
	}
	threads := max(1, min(d.threads, count/2))
	codesCanAgree := len(ends) == 1 && ends[0] >= blocks
	if threads > 1 && codesCanAgree {
		return img, s.together(threads, count, d.partBlocks/len(s.slots)*len(s.slots))
	}
	par.For(len(ends), threads, func(_, _ int) { s.apart() })
	return img, !s.fault.Load()
}

// lookups selects the table of each component. Pairs pay only for many blocks.
func (d *decoder) lookups(many bool) {
	for i := range d.comps {
		c := &d.comps[i]
		c.pairs = (*acLookup)(c.ac.lut)
		if i > 0 && c.ac == d.comps[i-1].ac {
			c.pairs = d.comps[i-1].pairs
		} else if many {
			c.pairs = c.pairs.pairs()
		}
	}
}

// intervals gives the end of the data of each restart interval in file. It reports
// false when the markers after them are not the usual ones.
func intervals(file []byte, count int) ([]int, bool) {
	var ends []int
	at := 0
	for i := range count {
		want := byte(rst0 + i%8)
		if i == count-1 {
			want = eoi
		}
		n := dataEnd(file[at:])
		if n < 0 || file[at+n+1] != want {
			return nil, false
		}
		ends = append(ends, at+n)
		at += n + 2
	}
	return ends, true
}

// dataEnd gives the length of the data before the next marker of file, or -1.
func dataEnd(file []byte) int {
	for at := 0; ; at += 2 {
		i := bytes.IndexByte(file[at:], 0xff)
		if i < 0 || at+i+1 == len(file) {
			return -1
		}
		if at += i; file[at+1] != 0 {
			return at
		}
	}
}

// unstuff adds data to buf, without the zero bytes that follow 0xff.
func unstuff(buf, data []byte) []byte {
	for {
		i := bytes.IndexByte(data, 0xff) + 1
		if i == 0 || i == len(data) {
			return append(buf, data...)
		}
		buf = append(buf, data[:i]...)
		data = data[i+1:]
	}
}

// newPart makes a part with room for the given number of blocks.
func (s *scan) newPart(room int) *part {
	return &part{
		scan: s, comps: append([]component(nil), s.comps...),
		blocks: make([][64]int32, room), ends: make([]uint8, room),
	}
}

// apart reads groups of restart intervals until none is left.
func (s *scan) apart() {
	p, group := s.newPart(0), 1+len(s.ends)/64
	for !s.fault.Load() {
		end := int(s.next.Add(int64(group)))
		for i := end - group; i < end; i++ {
			if i >= len(s.ends) {
				return
			}
			if !p.interval(i) {
				s.fault.Store(true)
				return
			}
		}
	}
}

// interval reads the restart interval i.
func (p *part) interval(i int) bool {
	from := 0
	if i > 0 {
		from = p.scan.ends[i-1] + 2
	}
	p.load(from, p.scan.ends[i], p.scan.ends[i])
	end := min(p.total, (i+1)*p.every)
	at := p.follow(mark{unit: i * p.every}, end)
	return at.unit == end && p.atEnd(at)
}

// load puts the data between two bytes of the file in the buffer, then the start of the
// data up to last, and zeros.
func (p *part) load(from, to, last int) {
	if most := to - from + 3*padding; cap(p.buf) < most {
		p.buf = make([]byte, 0, most)
	}
	buf := unstuff(p.buf[:0], p.data[from:to])
	p.size = len(buf)
	buf = unstuff(buf, p.data[to:min(last, to+2*padding)])
	p.buf = append(buf, make([]byte, padding)...)
}

// atEnd reports whether the bits before at end in the last byte of the part.
func (p *part) atEnd(at mark) bool {
	return (at.bit+7)/8 == p.size
}

// start goes to the unit at.
func (p *part) start(at mark) {
	p.seek(at.bit)
	for i := range p.comps {
		p.comps[i].pred = at.pred[i]
	}
}

// mark gives the place of the reader as the start of the given unit.
func (p *part) mark(unit int) mark {
	m := mark{unit: unit, bit: p.bit()}
	for i := range p.comps {
		m.pred[i] = p.comps[i].pred
	}
	return m
}

// follow reads and stores the units from at to end. It stops at the end of the part,
// and where a unit of the guess starts: p.first is that unit.
func (p *part) follow(at mark, end int) mark {
	i := 0
	p.first = len(p.guess)
	if at.unit == end || at.bit >= 8*p.size {
		return at
	}
	p.start(at)
	for unit := at.unit; ; unit++ {
		bit := p.bit()
		for i < len(p.guess) && p.guess[i].bit < bit {
			i++
		}
		if i < len(p.guess) && p.guess[i].bit == bit {
			p.first = i
			return p.mark(unit)
		}
		if unit == end || bit >= 8*p.size {
			return p.mark(unit)
		}
		if !p.unit(unit) {
			return mark{unit: -1}
		}
	}
}

// unit reads the blocks of a unit and stores their samples.
func (p *part) unit(unit int) bool {
	x, y := unit%p.cols, unit/p.cols
	for _, s := range p.slots {
		c := &p.comps[s.comp]
		end := p.block(c, &p.one)
		if end > 64 {
			return false
		}
		c.store(&p.one, end, 8*(y*c.v*c.stride+x*c.h)+s.at)
	}
	return true
}

// store puts the samples of b at the given place, and clears b.
func (c *component) store(b *[64]int32, end, at int) {
	dst := c.pix[at:][:7*c.stride+8]
	if end == 1 {
		flat(dst, c.stride, b[0])
		b[0] = 0
		return
	}
	idct(dst, c.stride, b)
}

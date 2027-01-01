package dither

import (
	"math"
	"math/bits"
	"sync"
)

const (
	blocks   = blockSide * blockSide * blockSide
	maxLanes = 8
)

type plane struct{ base, r, g, b float64 }

type blockForm struct {
	lane [4][2]uint64
	cand [maxLanes]uint8
	gap  uint16
	n    uint16
	open bool
}

var spots = makeSpots()

// makeSpots returns, for the whole numbers -1024 to 1023 (index modulo 2048),
// the clamped byte: its block index, and from bit 16 its place in the block.
func makeSpots() (t [2048]uint32) {
	for i := range t {
		c := uint32(min(max((i+1024)%2048-1024, 0), 255))
		t[i] = c>>blockShift | c%8<<16
	}
	return t
}

// spot returns the entry of spots for the channel value v, rounded.
func spot(v float64) uint32 { return spots[int(v+0.49999999999999994)&2047] }

// colorKey returns the key of a byte colour for match.
func colorKey(r, g, b uint8) uint32 { return spots[r]<<10 | spots[g]<<5 | spots[b] }

// match returns the entry nearest to the byte colour of key, as the full
// search over all entries does.
func (m *matcher) match(key uint32) uint8 {
	w := m.block[key%blocks]
	if w >= m.colors {
		return m.pick(key)
	}
	return uint8(w)
}

// pick returns the entry with the lowest lane for the colour of key.
func (m *matcher) pick(key uint32) uint8 {
	f := &m.forms[m.block[key%blocks]]
	lo, next := f.lowest(key, 0)
	if f.n > 4 {
		a, b := f.lowest(key, 1)
		lo, next = min(lo, a), min(max(lo, a), next, b)
	}
	if next-lo <= uint32(f.gap) {
		return m.settle(key)
	}
	return uint8(lo & m.low)
}

// lowest returns the lowest two lanes of half i of f for the colour of key.
func (f *blockForm) lowest(key uint32, i int) (lo, next uint32) {
	v := f.lane[0][i] + f.lane[1][i]*uint64(key>>26) + f.lane[2][i]*uint64(key>>21&7) + f.lane[3][i]*uint64(key>>16&7)
	v0, v1, v2, v3 := uint32(v&0xffff), uint32(v>>16&0xffff), uint32(v>>32&0xffff), uint32(v>>48)
	a, c := min(v0, v1), min(v2, v3)
	return min(a, c), min(max(v0, v1), max(v2, v3), max(a, c))
}

// settle matches the colour of key when the form of its block cannot.
func (m *matcher) settle(key uint32) uint8 {
	i := key % blocks
	if m.forms[m.block[i]].open {
		m.classify(i)
		return m.match(key)
	}
	c := [3]uint8{uint8(key>>7&0xf8 | key>>26), uint8(key>>2&0xf8 | key>>21&7), uint8(key<<3&0xf8 | key>>16&7)}
	return uint8(nearestIn(rgbToOklab(linearRGB(c)), m.plab, m.list(&m.forms[m.block[i]])))
}

// list returns the entries that can win in the block of f.
func (m *matcher) list(f *blockForm) []uint8 {
	if f.n > maxLanes {
		return m.all
	}
	return f.cand[:f.n]
}

// rootPlanes returns a plane near each LMS root in the cube of size blocks at
// r, g, b, and how far the root of a byte colour can be from its plane.
func (m *matcher) rootPlanes(r, g, b, size int) (fit [3]plane, slack [3]float64) {
	const side = blockSide + 1
	i, j := (r*side+g)*side+b, size*side
	k := i + j*side
	t := m.roots
	p0, p1, p2, p3, p4, p5, p6, p7 := &t[i], &t[i+size], &t[i+j], &t[i+j+size], &t[k], &t[k+size], &t[k+j], &t[k+j+size]
	sr, sg, sb := quarterStep(r, size), quarterStep(g, size), quarterStep(b, size)
	half := float64(4 * size)
	x, y, z := srgbLUT[8*r+4*size], srgbLUT[8*g+4*size], srgbLUT[8*b+4*size]
	for c := range fit {
		// Step 1: Get the sums and the differences of the eight corner roots.
		v0, v1, v2, v3 := float64(p0[c]), float64(p1[c]), float64(p2[c]), float64(p3[c])
		v4, v5, v6, v7 := float64(p4[c]), float64(p5[c]), float64(p6[c]), float64(p7[c])
		u0, u1, u2, u3 := v4+v0, v5+v1, v6+v2, v7+v3
		d0, d1, d2, d3 := v4-v0, v5-v1, v6-v2, v7-v3
		a0, a1, a2, a3 := u0+u1, u2+u3, u1-u0, u3-u2
		c0, c1, c2, c3 := d0+d1, d2+d3, d1-d0, d3-d2
		dr, dg, db := c0+c1, a1-a0, a2+a3
		p := plane{float64(0.125 * (a0 + a1 - dr - dg - db)), float64(dr * sr), float64(dg * sg), float64(db * sb)}
		// Step 2: Move the plane halfway to the root at the middle of the cube.
		at := p.base + float64(half*(p.r+p.g+p.b))
		sq := at * at
		mid := (dot(&mRGBToLMS[c], x, y, z) - float64(sq*at)) / (6 * sq)
		p.base += mid
		fit[c] = p
		slack[c] = float64(0.125*(math.Abs(a3-a2)+math.Abs(c1-c0)+math.Abs(c2+c3)+math.Abs(c3-c2))) + math.Abs(mid) + float64(2.5e-5*float64(size))
	}
	return fit, slack
}

// quarterStep returns a quarter of 1/n, with n the bytes from the corner at
// block i to the corner that is size blocks higher.
func quarterStep(i, size int) float64 {
	if i+size == blockSide {
		return 0.25 / float64(8*size-1)
	}
	return 0.25 / float64(8*size)
}

// classify stores the form of block i.
func (m *matcher) classify(i uint32) {
	r, g, b := int(i/blockSide/blockSide), int(i/blockSide%blockSide), int(i%blockSide)
	// Step 1: Find the entries that can win in the cube of eight blocks.
	if m.block[i] == m.colors {
		f, _ := m.contest(r&^1, g&^1, b&^1, 2, m.all)
		f.open, f.gap = true, math.MaxUint16
		e := m.store(&f)
		c := i &^ (blockSide*blockSide + blockSide + 1)
		for _, k := range [8]uint32{0, 1, blockSide, blockSide + 1} {
			m.block[c+k], m.block[c+k+blockSide*blockSide] = e, e
		}
	}
	// Step 2: Find those that can win in the block.
	if c := &m.forms[m.block[i]]; c.open {
		f, slack := m.contest(r, g, b, 1, m.list(c))
		if f.n > 1 {
			m.pack(&f, &slack)
		}
		m.block[i] = m.store(&f)
	}
}

// store returns the index of f in m.forms, or of the form of its only entry.
func (m *matcher) store(f *blockForm) uint16 {
	if f.n == 1 {
		return uint16(f.cand[0])
	}
	m.forms = append(m.forms, *f)
	return uint16(len(m.forms) - 1)
}

// contest returns a form with the entries of list that can win in the cube of
// size blocks at r, g, b. It leaves their planes in m.lane.
func (m *matcher) contest(r, g, b, size int, list []uint8) (f blockForm, slack [3]float64) {
	fit, slack := m.rootPlanes(r, g, b, size)
	half := float64(8*size-1) / 2
	// Step 1: Get the plane of each entry, and the lowest at the middle.
	w, low := 0, math.Inf(1)
	lane := m.lane[:len(list)]
	for i, j := range list {
		pb := &m.pair[j]
		a, p := &pb.grad, &lane[i]
		p.r, p.g, p.b = dot(a, fit[0].r, fit[1].r, fit[2].r), dot(a, fit[0].g, fit[1].g, fit[2].g), dot(a, fit[0].b, fit[1].b, fit[2].b)
		p.base = pb.b + dot(a, fit[0].base, fit[1].base, fit[2].base) + float64(half*(p.r+p.g+p.b))
		if p.base < low {
			w, low = i, p.base
		}
	}
	// Step 2: Keep the entries that can be below the plane of w.
	best := lane[w]
	pairs := m.pair[int(list[w])*len(m.plab):]
	for i, j := range list {
		l := &lane[i]
		p := plane{l.base - best.base, l.r - best.r, l.g - best.g, l.b - best.b}
		drop := float64(half * (math.Abs(p.r) + math.Abs(p.g) + math.Abs(p.b)))
		if i != w && p.base-drop > dot(&pairs[j].size, slack[0], slack[1], slack[2]) {
			continue
		}
		if f.n < maxLanes {
			p.base -= float64(half * (p.r + p.g + p.b))
			f.cand[f.n], lane[f.n] = j, p
		}
		f.n++
	}
	return f, slack
}

// pack stores the planes of the entries of f as whole numbers.
func (m *matcher) pack(f *blockForm, slack *[3]float64) {
	if f.n > maxLanes {
		f.gap = math.MaxUint16
		return
	}
	// Step 1: Get the range of the planes and the widest gap of two entries.
	lane := m.lane[:f.n]
	var lo plane
	top, gap := 1e-6, 0.0
	for j, p := range lane {
		lo = plane{min(lo.base, p.base), min(lo.r, p.r), min(lo.g, p.g), min(lo.b, p.b)}
		top = max(top, p.base+float64(7*(p.r+p.g+p.b)))
		for _, o := range f.cand[:j] {
			pb := &m.pair[int(o)*len(m.plab)+int(f.cand[j])]
			gap = max(gap, dot(&pb.size, slack[0], slack[1], slack[2]))
		}
	}
	// Step 2: Scale the planes to 16 bits above the entry number.
	unit := float64(m.low + 1)
	scale := (65000/unit - 30) / (top - lo.base - float64(7*(lo.r+lo.g+lo.b)))
	f.gap = uint16(min(float64(unit*(float64(gap*scale)+23))+unit-1, math.MaxUint16))
	f.lane[0] = [2]uint64{math.MaxUint64, math.MaxUint64}
	for j, p := range lane {
		i, s := j/4, j%4*16
		whole := func(v float64) uint64 { return uint64(float64(v*scale)+0.5) * uint64(m.low+1) << s }
		f.lane[0][i] = f.lane[0][i]&^(0xffff<<s) | whole(p.base-lo.base) | uint64(f.cand[j])<<s
		f.lane[1][i] |= whole(p.r - lo.r)
		f.lane[2][i] |= whole(p.g - lo.g)
		f.lane[3][i] |= whole(p.b - lo.b)
	}
}

// newForms returns the forms of the blocks that each of n entries wins, and
// then the form of an unknown cube.
func newForms(n int) (forms []blockForm, low uint32) {
	forms = make([]blockForm, n+1, 1024)
	forms[n].gap, forms[n].open = math.MaxUint16, true
	for i := range n {
		forms[i].lane[0] = [2]uint64{math.MaxUint64&^0xffff | uint64(i), math.MaxUint64}
	}
	return forms, 1<<bits.Len(uint(n-1)) - 1
}

var cornerRoots = sync.OnceValue(rootGrid)

// rootGrid returns the LMS roots at the 33^3 block corners, to 1e-7.
func rootGrid() [][3]float32 {
	const side = blockSide + 1
	out := make([][3]float32, side*side*side)
	for i := range out {
		c := linearRGB([3]uint8{uint8(gridByte(i / side / side)), uint8(gridByte(i / side % side)), uint8(gridByte(i % side))})
		for k := range 3 {
			out[i][k] = float32(nearRoot(dot(&mRGBToLMS[k], c[0], c[1], c[2])))
		}
	}
	return out
}

// nearRoot returns the cube root of x to a relative 1e-12, and 1e-10 for 0.
func nearRoot(x float64) float64 {
	x += 1e-30
	y := math.Float64frombits(math.Float64bits(x)/3 + 715094163<<32)
	for range 2 {
		c := float64(float64(y*y) * y)
		y *= (c + float64(2*x)) / (float64(2*c) + x)
	}
	return y
}

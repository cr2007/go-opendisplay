package dither

import (
	"math"
	"sort"
	"sync"
)

const (
	blockShift  = 3
	blockSide   = 256 >> blockShift
	blockMixed  = 0x8000
	boundSlack  = 1e-11
	tablePixels = 1 << 14
)

type matcher struct {
	plab   []oklab
	pair   []pairBound
	block  []uint16
	spans  []uint32
	cands  []uint8
	all    []uint8
	corner []gridPoint
}

type pairBound struct {
	pos, neg [3]float64
	b        float64
}

type gridPoint struct {
	lms, root, slope [3]float64
}

var blockCorners = sync.OnceValue(cornerGrid)

// newMatcher returns a matcher for the palette plab. An image of tablePixels
// pixels or more gets the block table; a smaller one matches each pixel
// against all entries (ADR 9 items 8e and 8g).
func newMatcher(plab []oklab, pixels int) *matcher {
	// Step 1: Make the pair bounds, the shared corner grid and the list of all entries.
	m := &matcher{plab: plab, pair: pairBounds(plab), corner: blockCorners()}
	m.all = make([]uint8, len(plab))
	for i := range m.all {
		m.all[i] = uint8(i)
	}
	if pixels < tablePixels {
		return m
	}
	// Step 2: Classify each coarse block of 16^3 bytes and its eight blocks.
	m.block = make([]uint16, blockSide*blockSide*blockSide)
	m.spans = append(make([]uint32, 0, blockSide*blockSide*blockSide/8), 0)
	m.cands = make([]uint8, 0, blockSide*blockSide*blockSide/2)
	for r := 0; r < blockSide; r += 2 {
		for g := 0; g < blockSide; g += 2 {
			for b := 0; b < blockSide; b += 2 {
				m.coarse(r, g, b)
			}
		}
	}
	return m
}

// coarse classifies the eight blocks of 8^3 bytes in the coarse block at
// r, g, b.
func (m *matcher) coarse(r, g, b int) {
	// Step 1: Find the entries that can win somewhere in the coarse block.
	lo, hi := m.box(r, g, b, 2)
	w := nearestIn(oklabOf(lo[0], lo[1], lo[2]), m.plab, m.all)
	var buf, tmp [256]uint8
	cand := m.contenders(w, m.all, lo, hi, buf[:0])
	// Step 2: Give each block the one winner, or classify it on its own.
	for i := range 8 {
		cr, cg, cb := r+i>>2, g+i>>1&1, b+i&1
		idx := (cr*blockSide+cg)*blockSide + cb
		if len(cand) == 1 {
			m.block[idx] = uint16(w)
			continue
		}
		lo, hi := m.box(cr, cg, cb, 1)
		m.classify(idx, cand, lo, hi, tmp[:0])
	}
}

// classify stores the winner of block i, or the list of the entries of cand
// that can win in it. tmp is scratch space.
func (m *matcher) classify(i int, cand []uint8, lo, hi *[3]float64, tmp []uint8) {
	// Step 1: Guess at the low corner and keep the entries that can beat or tie the guess.
	w := nearestIn(oklabOf(lo[0], lo[1], lo[2]), m.plab, cand)
	c := m.contenders(w, cand, lo, hi, tmp)
	// Step 2: Store the winner, or append the list and its end.
	if len(c) == 1 {
		m.block[i] = uint16(w)
		return
	}
	m.block[i] = blockMixed | uint16(len(m.spans)-1)
	m.cands = append(m.cands, c...)
	m.spans = append(m.spans, uint32(len(m.cands)))
}

// contenders appends to out, in index order, w and each entry of cand that
// can beat or tie w somewhere in the box lo to hi.
func (m *matcher) contenders(w int, cand []uint8, lo, hi *[3]float64, out []uint8) []uint8 {
	row := m.pair[w*len(m.plab):]
	for _, j := range cand {
		if int(j) == w || row[j].min(lo, hi) <= boundSlack {
			out = append(out, j)
		}
	}
	return out
}

// box returns the corner roots of the block of size*8 bytes at r, g, b.
func (m *matcher) box(r, g, b, size int) (lo, hi *[3]float64) {
	const side = blockSide + 1
	return &m.corner[(r*side+g)*side+b].root, &m.corner[((r+size)*side+g+size)*side+b+size].root
}

// nearest returns the palette index nearest to the sRGB bytes rgb, as the
// full search over all entries does.
func (m *matcher) nearest(rgb [3]uint8) int {
	return m.nearestAt(srgbLUT[rgb[0]], srgbLUT[rgb[1]], srgbLUT[rgb[2]], int(rgb[0]>>blockShift), int(rgb[1]>>blockShift), int(rgb[2]>>blockShift))
}

// nearestAt returns the palette index nearest to the linear colour x, y, z,
// which is in block r, g, b.
func (m *matcher) nearestAt(x, y, z float64, r, g, b int) int {
	if m.block == nil {
		return m.nearestMixed(x, y, z, r, g, b, m.all)
	}
	e := m.block[(r*blockSide+g)*blockSide+b]
	if e&blockMixed == 0 {
		return int(e)
	}
	i := e &^ blockMixed
	return m.nearestMixed(x, y, z, r, g, b, m.cands[m.spans[i]:m.spans[i+1]])
}

// nearestMixed returns the entry of cand nearest to the linear colour x, y, z
// in block r, g, b (ADR 9 item 8f).
func (m *matcher) nearestMixed(x, y, z float64, r, g, b int, cand []uint8) int {
	// Step 1: Get the exact LMS of the pixel and the corners of its block.
	l0, l1, l2 := dot(&mRGBToLMS[0], x, y, z), dot(&mRGBToLMS[1], x, y, z), dot(&mRGBToLMS[2], x, y, z)
	const side = blockSide + 1
	fa, fb := &m.corner[(r*side+g)*side+b], &m.corner[((r+1)*side+g+1)*side+b+1]
	// Step 2: Bound each cube root between the corner lines.
	var lo, hi [3]float64
	lo[0], hi[0] = rootBounds(l0, fa, fb, 0)
	lo[1], hi[1] = rootBounds(l1, fa, fb, 1)
	lo[2], hi[2] = rootBounds(l2, fa, fb, 2)
	// Step 3: Decide on the box, or compute the three roots.
	if w, ok := m.decide(cand, &lo, &hi); ok {
		return w
	}
	return nearestIn(oklabOf(libmCbrt(l0), libmCbrt(l1), libmCbrt(l2)), m.plab, cand)
}

// decide returns the entry of cand that beats all the others on the box lo
// to hi. It returns false when the box cannot decide.
func (m *matcher) decide(cand []uint8, lo, hi *[3]float64) (int, bool) {
	// Step 1: With two candidates, the sign of one pair bound decides.
	if len(cand) == 2 {
		i, j := int(cand[0]), int(cand[1])
		k := len(m.plab)
		vi, vj := m.pair[i*k+j].min(lo, hi), m.pair[j*k+i].min(lo, hi)
		w := j
		if vi > boundSlack {
			w = i
		}
		return w, max(vi, vj) > boundSlack
	}
	// Step 2: With more, the entry nearest to the centre of the box must beat all others.
	w := nearestIn(oklabOf((lo[0]+hi[0])/2, (lo[1]+hi[1])/2, (lo[2]+hi[2])/2), m.plab, cand)
	return w, m.beatsAll(w, cand, lo, hi)
}

// beatsAll reports whether w beats each other entry of cand on the whole box
// lo to hi.
func (m *matcher) beatsAll(w int, cand []uint8, lo, hi *[3]float64) bool {
	row := m.pair[w*len(m.plab):]
	for _, j := range cand {
		if int(j) != w && row[j].min(lo, hi) <= boundSlack {
			return false
		}
	}
	return true
}

// rootBounds returns a lower and an upper bound of the cube root of x, the
// LMS value of channel k between the corners pa and pb.
func rootBounds(x float64, pa, pb *gridPoint, k int) (lo, hi float64) {
	lo = pa.root[k] + float64((x-pa.lms[k])*pb.slope[k])
	hi = pb.root[k] + float64((x-pb.lms[k])*pb.slope[k])
	if pa.root[k] > 0 {
		hi = min(hi, pa.root[k]+float64((x-pa.lms[k])*pa.slope[k]))
	}
	return lo, hi
}

// nearestIn returns the entry of cand nearest to px. A tie goes to the lower
// index, as in the full search.
func nearestIn(px oklab, pal []oklab, cand []uint8) int {
	best, bestDist := 0, math.Inf(1)
	const wabSq = wab * wab
	for _, i := range cand {
		p := pal[i]
		dl, da, db := px.l-p.l, px.a-p.a, px.b-p.b
		d := float64(dl*dl) + float64(wabSq*(float64(da*da)+float64(db*db)))
		if d < bestDist {
			best, bestDist = int(i), d
		}
	}
	return best
}

// min returns the lowest value of the distance difference over the root box
// lo to hi (ADR 9 item 8c).
func (p *pairBound) min(lo, hi *[3]float64) float64 {
	s := float64(p.pos[0]*lo[0]) + float64(p.pos[1]*lo[1]) + float64(p.pos[2]*lo[2])
	t := float64(p.neg[0]*hi[0]) + float64(p.neg[1]*hi[1]) + float64(p.neg[2]*hi[2])
	return p.b + s + t
}

// pairBounds returns, at index i*len(plab)+j, the distance difference of
// entries j and i as a linear form of the LMS roots.
func pairBounds(plab []oklab) []pairBound {
	k := len(plab)
	w := [3]float64{1, wab * wab, wab * wab}
	out := make([]pairBound, k*k)
	for i, pi := range plab {
		for j, pj := range plab {
			ci, cj := [3]float64{pi.l, pi.a, pi.b}, [3]float64{pj.l, pj.a, pj.b}
			var p pairBound
			var a [3]float64
			// Step 1: Get the Lab gradient and constant, and map the gradient to the roots.
			for ax := range 3 {
				g := 2 * w[ax] * (ci[ax] - cj[ax])
				p.b = math.FMA(w[ax], float64(cj[ax]*cj[ax])-float64(ci[ax]*ci[ax]), p.b)
				for m := range 3 {
					a[m] = math.FMA(g, mLMSToLab[ax][m], a[m])
				}
			}
			// Step 2: Split the gradient by sign for the box minimum.
			for m := range 3 {
				p.pos[m], p.neg[m] = max(a[m], 0), min(a[m], 0)
			}
			out[i*k+j] = p
		}
	}
	return out
}

// cornerGrid returns the LMS value, the cube root and the root slope at each
// of the 33^3 block corners.
func cornerGrid() []gridPoint {
	const side = blockSide + 1
	out := make([]gridPoint, side*side*side)
	for r := range side {
		for g := range side {
			for b := range side {
				v := mRGBToLMS.mul([3]float64{srgbLUT[gridByte(r)], srgbLUT[gridByte(g)], srgbLUT[gridByte(b)]})
				p := &out[(r*side+g)*side+b]
				p.lms = v
				for k := range 3 {
					p.root[k] = libmCbrt(v[k])
					p.slope[k] = 1 / (3 * p.root[k] * p.root[k])
				}
			}
		}
	}
	return out
}

// gridByte returns the byte value of grid line i. The last line is 255.
func gridByte(i int) int { return min(i<<blockShift, 255) }

// linearBlock returns the index of a block whose linear range holds v.
func linearBlock(v float64) uint8 {
	return uint8(sort.Search(blockSide-1, func(i int) bool { return v <= srgbLUT[gridByte(i+1)] }))
}

// oklabOf returns the Oklab colour of the LMS roots l, m, s.
func oklabOf(l, m, s float64) oklab {
	return oklab{dot(&mLMSToLab[0], l, m, s), dot(&mLMSToLab[1], l, m, s), dot(&mLMSToLab[2], l, m, s)}
}

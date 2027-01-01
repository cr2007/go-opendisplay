package dither

import (
	"math"
	"sort"
	"sync"
)

const (
	blockShift = 3
	blockSide  = 256 >> blockShift
	boundSlack = 1e-11
)

type matcher struct {
	plab   []oklab
	pair   []pairBound
	block  *[blocks]uint16
	forms  []blockForm
	low    uint32
	colors uint16
	lane   []plane
	all    []uint8
	roots  [][3]float32
}

type pairBound struct {
	grad, size [3]float64
	b          float64
}

type gridPoint struct {
	lms, root, slope [3]float64
}

var blockCorners = sync.OnceValue(cornerGrid)

// newMatcher returns a matcher for the palette plab.
func newMatcher(plab []oklab) *matcher {
	m := &matcher{plab: plab, pair: pairBounds(plab), roots: cornerRoots(), block: new([blocks]uint16)}
	m.all = make([]uint8, len(plab))
	for i := range m.all {
		m.all[i] = uint8(i)
	}
	m.forms, m.low = newForms(len(plab))
	m.colors = uint16(len(plab))
	for i := range m.block {
		m.block[i] = m.colors
	}
	m.lane = make([]plane, len(plab))
	return m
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
	c := blockCorners()
	return &c[(r*side+g)*side+b].root, &c[((r+size)*side+g+size)*side+b+size].root
}

// nearest returns the palette index nearest to the sRGB bytes r, g, b, as the
// full search over all entries does.
func (m *matcher) nearest(r, g, b uint8) int { return int(m.match(colorKey(r, g, b))) }

// nearestAt returns the palette index nearest to the linear colour x, y, z,
// which is in block r, g, b.
func (m *matcher) nearestAt(x, y, z float64, r, g, b int) int {
	i := uint32((r*blockSide+g)*blockSide + b)
	e := m.block[i]
	if e == m.colors {
		e = m.classifyBox(i, r, g, b)
	}
	if e < m.colors {
		return int(e)
	}
	return m.nearestMixed(x, y, z, r, g, b, m.list(&m.forms[e]))
}

// classifyBox stores and returns the index of the form of block i at r, g, b,
// for linear colours: the form has the entries, but no planes.
func (m *matcher) classifyBox(i uint32, r, g, b int) uint16 {
	lo, hi := m.box(r, g, b, 1)
	w := nearestIn(oklabOf(lo[0], lo[1], lo[2]), m.plab, m.all)
	var buf [256]uint8
	c := m.contenders(w, m.all, lo, hi, buf[:0])
	e := uint16(w)
	if len(c) > 1 {
		f := blockForm{n: uint16(len(c))}
		copy(f.cand[:], c)
		e = uint16(len(m.forms))
		m.forms = append(m.forms, f)
	}
	m.block[i] = e
	return e
}

// nearestMixed returns the entry of cand nearest to the linear colour x, y, z
// in block r, g, b (ADR 9 item 8f).
func (m *matcher) nearestMixed(x, y, z float64, r, g, b int, cand []uint8) int {
	l0, l1, l2 := dot(&mRGBToLMS[0], x, y, z), dot(&mRGBToLMS[1], x, y, z), dot(&mRGBToLMS[2], x, y, z)
	const side = blockSide + 1
	c := blockCorners()
	fa, fb := &c[(r*side+g)*side+b], &c[((r+1)*side+g+1)*side+b+1]
	var lo, hi [3]float64
	lo[0], hi[0] = rootBounds(l0, fa, fb, 0)
	lo[1], hi[1] = rootBounds(l1, fa, fb, 1)
	lo[2], hi[2] = rootBounds(l2, fa, fb, 2)
	if w, ok := m.decide(cand, &lo, &hi); ok {
		return w
	}
	return nearestIn(oklabOf(libmCbrt(l0), libmCbrt(l1), libmCbrt(l2)), m.plab, cand)
}

// decide returns the entry of cand that beats all the others on the box lo
// to hi. It returns false when the box cannot decide.
func (m *matcher) decide(cand []uint8, lo, hi *[3]float64) (int, bool) {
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
	w := nearestIn(oklabOf((lo[0]+hi[0])/2, (lo[1]+hi[1])/2, (lo[2]+hi[2])/2), m.plab, cand)
	return w, m.beatsAll(w, cand, lo, hi)
}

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
	return p.b + float64(0.5*(dot(&p.grad, lo[0]+hi[0], lo[1]+hi[1], lo[2]+hi[2])-dot(&p.size, hi[0]-lo[0], hi[1]-lo[1], hi[2]-lo[2])))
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
			// Step 2: Store the gradient and its size.
			for m := range 3 {
				p.grad[m], p.size[m] = a[m], math.Abs(a[m])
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

func gridByte(i int) int { return min(i<<blockShift, 255) }

// linearBlock returns the index of a block whose linear range holds v.
func linearBlock(v float64) uint8 {
	return uint8(sort.Search(blockSide-1, func(i int) bool { return v <= srgbLUT[gridByte(i+1)] }))
}

// oklabOf returns the Oklab colour of the LMS roots l, m, s.
func oklabOf(l, m, s float64) oklab {
	return oklab{dot(&mLMSToLab[0], l, m, s), dot(&mLMSToLab[1], l, m, s), dot(&mLMSToLab[2], l, m, s)}
}

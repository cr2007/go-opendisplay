//go:build !purego

package imaging

import (
	"image"

	"golang.org/x/sys/cpu"
)

var hasAVX2 = cpu.X86.HasAVX2

//go:noescape
func hRowsAVX2(p, q, a, b *byte, start *int32, k *uint32, groups, quads int)

//go:noescape
func vRowAVX2(dst *byte, rows **byte, k *uint32, x, pairs, blocks int)

// split gives the two digits of the weight k = high<<16 + low: low has 16 bits with
// a sign, and high has 8.
func split(k int32) (low, high uint32) {
	l := int16(k)
	return uint32(uint16(l)), uint32(uint8((k - int32(l)) >> 16))
}

// fits reports whether the absolute weights of each output pixel add up to
// maxWeights at most, so that no sum of the AVX2 code overflows.
func (f filter) fits() bool {
	for i := 0; i < len(f.kk); i += f.ksize {
		sum := int64(0)
		for _, k := range f.kk[i:][:f.ksize] {
			sum += max(int64(k), -int64(k))
		}
		if sum > maxWeights {
			return false
		}
	}
	return true
}

type hTaps struct {
	w, groups int
	last      int
	start     []int32
	k         []uint32
}

// newHTaps packs f for w output pixels from rows of inW pixels: 4 pixels together,
// in groups of 4 taps. The last 4 pixels can overlap the 4 before them. It reports
// false when a row is shorter than the groups of one pixel.
func newHTaps(f filter, w, inW int) (hTaps, bool) {
	most := 0
	for xx := range w {
		most = max(most, f.bounds[xx*2+1])
	}
	groups, n := (most+3)/4, (w+3)/4*4
	if 4*groups > inW {
		return hTaps{}, false
	}
	t := hTaps{w, groups, 4*inW - 1, make([]int32, n), make([]uint32, 3*n*groups)}
	taps := make([]int32, 4*groups)
	for i := range n {
		// Step 1: Move the first tap to the left when the last group ends after the row.
		xx := min(i/4*4, w-4) + i%4
		xmin, xmax := f.bounds[xx*2], f.bounds[xx*2+1]
		first := min(xmin, inW-4*groups)
		t.start[i] = int32(4 * first)
		clear(taps)
		copy(taps[xmin-first:], f.kk[xx*f.ksize:][:xmax])
		// Step 2: Pack each group: 4 low digits, then the high digits of the taps 0, 2, 1 and 3.
		for g := range groups {
			l0, h0 := split(taps[4*g])
			l1, h1 := split(taps[4*g+1])
			l2, h2 := split(taps[4*g+2])
			l3, h3 := split(taps[4*g+3])
			at := t.k[3*(i/4*4*groups+4*g+i%4):][:3]
			at[0], at[1], at[2] = l0|l1<<16, l2|l3<<16, h0|h2<<8|h1<<16|h3<<24
		}
	}
	return t, true
}

// rows filters the source rows a and b into the pixels of p and of q. It panics
// when a source row is not whole.
func (t hTaps) rows(p, q, a, b []byte) {
	_, _ = a[t.last], b[t.last]
	p, q = p[:4*t.w], q[:4*t.w]
	hRowsAVX2(&p[0], &q[0], &a[0], &b[0], &t.start[0], &t.k[0], t.groups, t.w/4)
	if n := t.w / 4 * 4; n != t.w {
		x := 4 * (t.w - 4)
		hRowsAVX2(&p[x], &q[x], &a[0], &b[0], &t.start[n], &t.k[3*n*t.groups], t.groups, 1)
	}
}

type vTaps struct {
	pairs int
	k     []uint32
}

// newVTaps packs f for h output rows, in pairs of taps: 2 low digits, then the 2
// high digits twice.
func newVTaps(f filter, h int) vTaps {
	t := vTaps{pairs: (f.ksize + 1) / 2}
	t.k = make([]uint32, 2*t.pairs*h)
	for yy := range h {
		at := t.k[2*yy*t.pairs:][:2*t.pairs]
		for tap, k := range f.kk[yy*f.ksize:][:f.ksize] {
			low, high := split(k)
			at[tap/2*2] |= low << (tap % 2 * 16)
			at[tap/2*2+1] |= high * (1 + 1<<16) << (tap % 2 * 8)
		}
	}
	return t
}

// row filters the columns of rows, one pointer for each tap, into the output row yy.
func (t vTaps) row(dst []byte, rows []*byte, yy int) {
	if len(rows)%2 != 0 {
		rows = append(rows, rows[0])
	}
	k := &t.k[2*yy*t.pairs]
	vRowAVX2(&dst[0], &rows[0], k, 0, len(rows)/2, len(dst)/32)
	if len(dst)%32 != 0 {
		vRowAVX2(&dst[0], &rows[0], k, len(dst)-32, len(rows)/2, 1)
	}
}

// fastPass is passHV with AVX2: it filters the rows of in with fh to w pixels, then the
// columns with fv. An empty filter skips its pass. It gives nil when the processor
// or the size does not allow it.
func fastPass(in picture, w, offset int, fh, fv filter) rowMaker {
	if !hasAVX2 || w < 8 {
		return nil
	}
	if !fh.fits() || !fv.fits() {
		return nil
	}
	var ht hTaps
	if fh.ksize > 0 {
		var ok bool
		if ht, ok = newHTaps(fh, w, in.w); !ok {
			return nil
		}
	}
	if fv.ksize == 0 {
		return func() func(out *image.RGBA, y0, y1 int) {
			buf := in.buffer()
			return func(out *image.RGBA, y0, y1 int) {
				for y := y0; y < y1; y += 2 {
					next := min(y+1, y1-1)
					a, b := in.pair(buf, y+offset, next+offset)
					ht.rows(out.Pix[(y-y0)*out.Stride:], out.Pix[(next-y0)*out.Stride:], a, b)
				}
			}
		}
	}
	vt := newVTaps(fv, len(fv.bounds)/2)
	return func() func(out *image.RGBA, y0, y1 int) { return fastRing(in, w, offset, ht, fv, vt) }
}

// fastRing is ringRows with AVX2. The ring holds RGBA rows; with no ht, they are
// the rows of in.
func fastRing(in picture, w, offset int, ht hTaps, fv filter, vt vTaps) func(out *image.RGBA, y0, y1 int) {
	size := 4 * w
	last := in.h - offset - 1
	n := fv.ksize + 1
	var space, buf []byte
	if ht.groups > 0 {
		space, buf = make([]byte, n*size), in.buffer()
	} else if !in.raw {
		space = make([]byte, n*size)
	}
	ring, tag := make([]*byte, n), make([]int, n)
	slot := func(y int) []byte {
		if space == nil {
			return nil
		}
		return space[y%n*size:][:size]
	}
	// Step 1: Make a function that puts the row y, or the rows y and y+1, into the ring.
	fill := func(y int) {
		if ht.groups == 0 {
			ring[y%n], tag[y%n] = &in.row(slot(y), y+offset)[:size][0], y+1
			return
		}
		next := min(y+1, last)
		a, b := in.pair(buf, y+offset, next+offset)
		p, q := slot(y), slot(next)
		ht.rows(p, q, a, b)
		ring[y%n], tag[y%n] = &p[0], y+1
		ring[next%n], tag[next%n] = &q[0], next+1
	}
	// Step 2: Filter the columns.
	rows := make([]*byte, 0, fv.ksize+1)
	return func(out *image.RGBA, y0, y1 int) {
		for yy := y0; yy < y1; yy++ {
			rows = rows[:0]
			for y := fv.bounds[yy*2]; y < fv.bounds[yy*2]+fv.bounds[yy*2+1]; y++ {
				if tag[y%n] != y+1 {
					fill(y)
				}
				rows = append(rows, ring[y%n])
			}
			vt.row(out.Pix[(yy-y0)*out.Stride:][:size], rows, yy)
		}
	}
}

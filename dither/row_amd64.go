//go:build !purego

package dither

import "golang.org/x/sys/cpu"

var useAVX2 = cpu.X86.HasAVX2 && cpu.X86.HasBMI1

type rowArgs struct {
	out    *uint8
	sums   *float64
	errs   *float64
	snap   *uint16
	block  *uint16
	forms  *blockForm
	pal    *[4]float64
	colors int
	low    int
	x      int
	step   int
	n      int
	w      int
	w1, w2 float64
	c, b   [4]float64
}

// rowAVX2 matches a.n pixels from a.x on, and stops at one that needs match.
//
//go:noescape
func rowAVX2(a *rowArgs)

// sumAVX2 is addTaps for n values, with n a multiple of 16 above 0.
//
//go:noescape
func sumAVX2(sums *float64, pix *uint8, taps *tapRow, ntaps, n int)

// fastRow does the work of row and returns true, for a palette of at most
// four entries.
func (d *diffuser) fastRow(out []uint8, sums, errs []float64, snap []uint16, reverse bool) bool {
	m, n := d.m, len(out)
	if !useAVX2 || len(m.plab) > 4 {
		return false
	}
	_, _, _ = sums[3*n+12], errs[3*n+11], snap[n-1]
	a := rowArgs{out: &out[0], sums: &sums[6], errs: &errs[6], snap: &snap[0], block: &m.block[0], pal: &d.pal[0],
		colors: len(m.plab), low: int(m.low), step: 1, n: n, w: -1, w1: d.near[0], w2: d.near[1]}
	if reverse {
		a.x, a.step = n-1, -1
	}
	for i := range 3 {
		a.c[i] = min(max(sums[3*a.x+6+i], 0), 255)
		a.b[i] = sums[3*(a.x+a.step)+6+i]
	}
	for {
		a.forms = &m.forms[0]
		rowAVX2(&a)
		if a.n == 0 {
			return true
		}
		a.w = int(m.match(spot(a.c[0])<<10 | spot(a.c[1])<<5 | spot(a.c[2])))
	}
}

// fastSums does the work of addTaps for the first values, and returns how many.
func fastSums(sums []float64, pix []byte, taps []tapRow) int {
	n := len(sums) &^ 15
	if !useAVX2 || n == 0 {
		return 0
	}
	for _, t := range taps {
		_ = t.errs[n-1]
	}
	_ = pix[n-1]
	sumAVX2(&sums[0], &pix[0], &taps[0], len(taps), n)
	return n
}

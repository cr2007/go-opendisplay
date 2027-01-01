//go:build !purego

package dither

import (
	"bytes"
	"compress/flate"
	_ "embed"
	"io"
	"math"
	"slices"
	"sync"

	"golang.org/x/sys/cpu"
)

const (
	laneCount  = 8
	laneValues = 3 * laneCount
	laneColumn = 32
	lanePad    = 4
	laneWidth  = 32 * laneCount
)

var useLanes = useAVX2 && cpu.X86.HasFMA

//go:embed mono.bin
var monoFile []byte

var monoLimits = sync.OnceValue(readLimits)

// readLimits returns a table: 255 minus the lowest green that is nearer to
// white than to black, for red r and blue b at r*256+b+7.
func readLimits() []byte {
	t := make([]byte, 7+1<<16)
	_, _ = io.ReadFull(flate.NewReader(bytes.NewReader(monoFile)), t[7:])
	for i, v := 1, t[7:]; i < len(v); i++ {
		if i%256 == 0 {
			v[i] += v[i-256]
		} else {
			v[i] += v[i-1]
		}
	}
	return t
}

type laneArgs struct {
	//lint:ignore U1000 lanes_amd64.s uses it
	at     [laneCount]uint16
	prev   *float64
	cur    *float64
	sums   *float64
	px     *uint32
	wins   *uint8
	limits *byte
	part   int
	step   int
	pixel  int
	win    int
	n      int
}

// lanesAVX2 matches a.n pixels of each part, and keeps the sums and the bytes.
//
//go:noescape
func lanesAVX2(a *laneArgs)

// againAVX2 does it again from the sums, until two pixels keep their errors.
//
//go:noescape
func againAVX2(a *laneArgs)

// pixelsAVX2 makes pixels of four bytes, the last one 0 if it is not an ink.
//
//go:noescape
func pixelsAVX2(px *uint32, pix *uint8, snap *uint16, n int) (ink bool)

// tinyAVX2 reports whether an error is below 2^-962, but not 0.
//
//go:noescape
func tinyAVX2(errs *float64, n int) bool

// winsAVX2 sets out to bit lane of each of the n bytes of wins, for n from 32.
//
//go:noescape
func winsAVX2(out, wins *uint8, n, lane int)

type lanes struct {
	a     laneArgs
	errs  [2][]float64
	sums  []float64
	px    []uint32
	wins  []uint8
	n     int
	wait  int
	fail  int
	good  int
	plain bool
}

// newLanes returns the lanes that match a row in eight parts at the same time,
// or nil if they cannot do it for this width, palette and kernel.
func newLanes(w int, pal [][3]uint8, kernel []kernelTap, serpentine bool) *lanes {
	mono, burkes := slices.Equal(pal, [][3]uint8{{}, {255, 255, 255}}), slices.Equal(kernel, kernels[Burkes])
	wide := w >= laneWidth && w%laneCount == 0
	fits := useLanes && mono && burkes && serpentine && wide
	if !fits {
		return nil
	}
	// Step 1: Put the rows at other distances than a multiple of 4096 bytes.
	n := w / laneCount
	size := (n + 2*lanePad) * laneColumn
	gap := (size+511)&^511 + 168
	buf := make([]float64, 2*gap+size)
	return &lanes{errs: [2][]float64{buf[:size], buf[gap:]}, sums: buf[2*gap:], px: make([]uint32, w+4), wins: make([]uint8, n), n: n}
}

// row matches row y as addTaps and diffuser.row do. It returns false if they
// must do it. ring holds their errors.
func (l *lanes) row(out []uint8, pix []byte, snap []uint16, ring []float64, y int) bool {
	if l == nil || !l.turn(ring, 3*(len(out)+4), y) {
		return false
	}
	w, n, cur := len(out), l.n, l.errs[y&1]
	_, _ = pix[3*w-1], snap[w-1]
	ink := pixelsAVX2(&l.px[2], &pix[0], &snap[0], w)
	x, step := 0, 1
	if y%2 == 1 {
		x, step = n-1, -1
	}
	l.match(l.errs[y&1^1], cur, x, step)
	// Step 1: Give up if an error is too small for exact products.
	if l.tiny(cur) {
		return l.turn(ring, 3*(w+4), y)
	}
	// Step 2: Copy the first errors of each part to the end of the part before.
	copyColumn(cur, x+n*step, x, step)
	copyColumn(cur, x+(n+1)*step, x+step, step)
	for k := range laneCount {
		winsAVX2(&out[k*n], &l.wins[0], n, k)
	}
	// Step 3: An ink is black now. Set the white ones.
	if ink {
		for i, s := range snap[:w] {
			out[i] |= uint8(s >> 1)
		}
	}
	return true
}

// turn reports whether the lanes match row y, and moves the errors of the row
// before to the code that reads them.
func (l *lanes) turn(ring []float64, stride, y int) bool {
	plain := l.wait > 0
	if plain {
		l.wait--
	}
	if plain == l.plain {
		return !plain
	}
	prev := l.errs[y&1^1]
	l.move(ring[(y+2)%3*stride:][:stride], prev, plain)
	l.plain = plain || l.tiny(prev)
	return !l.plain
}

// tiny reports whether an error is too small for exact products. Then the
// plain code does all rows from now on.
func (l *lanes) tiny(errs []float64) bool {
	if !tinyAVX2(&errs[lanePad*laneColumn], l.n) {
		return false
	}
	l.wait = math.MaxInt
	return true
}

// match matches the pixels of the parts from column x on. The errors before a
// part are 0 first, and then those of the part before it, until they agree.
func (l *lanes) match(prev, cur []float64, x, step int) {
	column := func(x int) int { return (x + lanePad) * laneColumn }
	clear(cur[column(x-step):][:laneValues])
	clear(cur[column(x-2*step):][:laneValues])
	l.a = laneArgs{prev: &prev[column(x-2*step)], cur: &cur[column(x-step)], sums: &l.sums[column(x)], px: &l.px[2+x], wins: &l.wins[x],
		limits: &monoLimits()[0], part: 4 * l.n, step: 8 * laneColumn * step, pixel: 4 * step, win: step, n: l.n}
	lanesAVX2(&l.a)
	// Step 1: A part is right when the part before it is. Stop after the last one.
	steps := l.n
	for range laneCount - 1 {
		end := x + l.n*step
		if copyColumn(cur, x-step, end-step, -step)|copyColumn(cur, x-2*step, end-2*step, -step) == 0 {
			break
		}
		l.a.n = l.n
		againAVX2(&l.a)
		steps += l.n - l.a.n
		if l.a.n > 0 {
			break
		}
	}
	// Step 2: Leave some rows to the plain code if this one took too long.
	l.good++
	if steps > 5*l.n {
		l.fail, l.good = min(4*l.fail+3, 127), 0
		l.wait = l.fail
	} else if l.good == 8 {
		l.fail = 0
	}
}

// laneAt returns the place of channel c of part k in a column.
func laneAt(k, c int) int { return k>>1&1*12 + c*4 + k&1 + k>>2*2 }

var laneNext, laneLast = laneShift(1), laneShift(-1)

// laneShift returns, for each place in a column, the place of the part that is
// by parts away, or laneValues if there is none.
func laneShift(by int) (at [laneValues]uint8) {
	for i := range laneValues {
		k, c := i/3, i%3
		at[laneAt(k, c)] = laneValues
		if uint(k+by) < laneCount {
			at[laneAt(k, c)] = uint8(laneAt(k+by, c))
		}
	}
	return at
}

// copyColumn sets each part of column to to column from of the next part, or
// of the part before if by is negative. It returns 0 if nothing changes.
func copyColumn(errs []float64, to, from, by int) (diff uint64) {
	at := &laneNext
	if by < 0 {
		at = &laneLast
	}
	s, d := *(*[laneColumn]float64)(errs[(from+lanePad)*laneColumn:]), (*[laneValues]float64)(errs[(to+lanePad)*laneColumn:])
	s[laneValues] = 0
	for i, j := range at {
		v := s[j%laneColumn]
		diff |= math.Float64bits(d[i]) ^ math.Float64bits(v)
		d[i] = v
	}
	return diff
}

// move copies the errors of a row from the lanes to row if out is set, and
// from row to the lanes if not.
func (l *lanes) move(row, errs []float64, out bool) {
	for i := range laneValues {
		k, c := i/3, i%3
		r, e := row[3*k*l.n+c:], errs[(lanePad-2)*laneColumn+laneAt(k, c):]
		for x := range l.n + 4 {
			if a, b := &r[3*x], &e[x*laneColumn]; out {
				*a = *b
			} else {
				*b = *a
			}
		}
	}
}

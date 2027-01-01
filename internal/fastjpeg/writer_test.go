package fastjpeg

import (
	"bytes"
	"math/rand/v2"
	"slices"
)

type layout struct {
	w, h    int
	luma    byte
	grey    bool
	restart int
	most    int32
	quant   int
}

type writer struct {
	r   *rand.Rand
	out []byte
	acc uint32
	n   int
}

// put adds the low n bits of v, and a zero byte after each 0xff.
func (w *writer) put(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		w.acc = w.acc<<1 | v>>i&1
		if w.n++; w.n == 8 {
			w.out = append(w.out, byte(w.acc))
			if byte(w.acc) == 0xff {
				w.out = append(w.out, 0)
			}
			w.acc, w.n = 0, 0
		}
	}
}

// marker fills the last byte with ones and adds the marker m.
func (w *writer) marker(m byte) {
	if w.n > 0 {
		w.put(0xff, 8-w.n)
	}
	w.out = append(w.out, 0xff, m)
}

// segment adds the marker m and the parts.
func (w *writer) segment(m byte, parts ...[]byte) {
	body := bytes.Join(parts, nil)
	n := len(body) + 2
	w.out = append(w.out, 0xff, m, byte(n>>8), byte(n))
	w.out = append(w.out, body...)
}

type codes struct {
	counts, vals []byte
	code, size   [256]uint32
}

// newCodes gives the symbols, in a random order, codes with the counts of each length.
// The symbol of a small value without zeros before it often has the shortest code.
func newCodes(r *rand.Rand, counts, vals []byte) *codes {
	t := &codes{counts: counts, vals: vals}
	r.Shuffle(len(vals), func(i, j int) { vals[i], vals[j] = vals[j], vals[i] })
	if small := slices.Index(vals, 1); r.IntN(2) == 0 {
		vals[0], vals[small] = vals[small], vals[0]
	}
	code, at := uint32(0), 0
	for n, count := range counts {
		for range count {
			t.code[vals[at]], t.size[vals[at]] = code, uint32(n+1)
			code++
			at++
		}
		code <<= 1
	}
	return t
}

// symbol writes the code of run and the size of v, then the bits of v.
func (w *writer) symbol(t *codes, run int, v int32) {
	size, bits := 0, v
	for a := max(v, -v); a > 0; a >>= 1 {
		size++
	}
	if v < 0 {
		bits = v + 1<<size - 1
	}
	s := run<<4 | size
	w.put(t.code[s], int(t.size[s]))
	w.put(uint32(bits), size)
}

// block writes the difference diff, then random coefficients of none, few, many or
// all places, from -most to most, with few or many zeros.
func (w *writer) block(dc, ac *codes, diff, most int32) {
	w.symbol(dc, 0, diff)
	run, count := 0, []int{0, w.r.IntN(6), w.r.IntN(64), 63}[w.r.IntN(4)]
	zeros := w.r.IntN(10)
	for range count {
		v := w.r.Int32N(2*most+1) - most
		if w.r.IntN(10) < zeros {
			v = 0
		}
		if v == 0 {
			run++
			continue
		}
		for ; run > 15; run -= 16 {
			w.symbol(ac, 15, 0)
		}
		w.symbol(ac, run, v)
		run = 0
	}
	if count < 63 || run > 0 {
		w.symbol(ac, 0, 0)
	}
}

// randomFile makes a file of random coefficients and random tables with the layout l.
func randomFile(r *rand.Rand, l layout) []byte {
	// Step 1: Make the tables, with all symbols of a file with 8 bits.
	dcVals, acVals := make([]byte, 12), []byte{0, 0xf0}
	for i := range dcVals {
		dcVals[i] = byte(i)
	}
	for i := range 160 {
		acVals = append(acVals, byte(i/10<<4|i%10+1))
	}
	dc := newCodes(r, []byte{0, 1, 5, 1, 1, 1, 1, 1, 1, 0, 0, 0, 0, 0, 0, 0}, dcVals)
	ac := newCodes(r, []byte{0, 2, 1, 3, 3, 2, 4, 3, 5, 5, 4, 4, 0, 0, 1, 125}, acVals)
	quant := make([]byte, 64)
	for i := range quant {
		quant[i] = byte(1 + r.IntN(l.quant))
	}
	// Step 2: Write the headers.
	w := &writer{r: r, out: []byte{0xff, soi}}
	frame := []byte{8, byte(l.h >> 8), byte(l.h), byte(l.w >> 8), byte(l.w), 3, 1, l.luma, 0, 2, 0x11, 0, 3, 0x11, 0}
	scan := []byte{3, 1, 0, 2, 0, 3, 0, 0, 63, 0}
	h, v := int(l.luma>>4), int(l.luma&15)
	blocks := []int{h * v, 1, 1}
	if l.grey {
		h, v, blocks = 1, 1, []int{1}
		frame, scan = frame[:9], []byte{1, 1, 0, 0, 63, 0}
		frame[5] = 1
	}
	w.segment(dqt, []byte{0}, quant)
	w.segment(sof0, frame)
	w.segment(dht, []byte{0}, dc.counts, dc.vals, []byte{0x10}, ac.counts, ac.vals)
	w.segment(dri, []byte{byte(l.restart >> 8), byte(l.restart)})
	w.segment(sos, scan)
	// Step 3: Write the blocks.
	w.units((l.w+8*h-1)/(8*h)*((l.h+8*v-1)/(8*v)), blocks, l, dc, ac)
	return w.out
}

// units writes total units with the given count of blocks for each component.
func (w *writer) units(total int, blocks []int, l layout, dc, ac *codes) {
	pred := make([]int32, len(blocks))
	for unit := range total {
		newInterval := l.restart > 0 && unit > 0 && unit%l.restart == 0
		if newInterval {
			w.marker(rst0 + byte(unit/l.restart-1)%8)
			clear(pred)
		}
		for c, n := range blocks {
			for range n {
				v := w.r.Int32N(2*l.most+1) - l.most
				w.block(dc, ac, v-pred[c], l.most)
				pred[c] = v
			}
		}
	}
	w.marker(eoi)
}

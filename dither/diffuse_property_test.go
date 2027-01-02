package dither

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func scatterDiffusion(pix []byte, w, h int, pal [][3]uint8, snap []uint16, kernel []kernelTap, serpentine bool) []uint8 {
	m := newMatcher(paletteLab(pal))
	buf := workBuffer(pix)
	out := make([]uint8, w*h)
	for y := range h {
		reverse := serpentine && y%2 == 1
		for xi := range w {
			x := xi
			if reverse {
				x = w - 1 - xi
			}
			i := y*w + x
			if snap != nil && snap[i] != 0 {
				out[i] = uint8(snap[i] - 1)
				continue
			}
			best, e0, e1, e2 := quantize(buf[3*i], buf[3*i+1], buf[3*i+2], m, pal)
			out[i] = uint8(best)
			for _, t := range kernel {
				dx := t.dx
				if reverse {
					dx = -dx
				}
				nx, ny := x+dx, y+t.dy
				if nx >= 0 && nx < w && ny < h {
					b := buf[3*(ny*w+nx):][:3]
					b[0] += float64(e0 * t.w)
					b[1] += float64(e1 * t.w)
					b[2] += float64(e2 * t.w)
				}
			}
		}
	}
	return out
}

var mono = [][3]uint8{{0, 0, 0}, {255, 255, 255}}

// drawKind returns a picture of a kind where guesses agree late or soon: noise,
// one grey, a gradient, doubled pixels, few colours with inks, and two kinds
// whose errors get smaller than a normal number (blue with dots, rows with inks).
func drawKind(r *rand.Rand, kind, w, h int) (pix []byte, snap []uint16) {
	pix, snap = make([]byte, 3*w*h), make([]uint16, w*h)
	grey, dx, dy := r.IntN(256), r.IntN(5), r.IntN(5)
	for i := range snap {
		x, y := i%w, i/w
		c := pix[3*i:][:3]
		switch kind % 7 {
		case 0:
			c[0], c[1], c[2] = uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256))
		case 1:
			c[0], c[1], c[2] = uint8(grey), uint8(grey), uint8(grey)
		case 2:
			v := min((grey+x*dx+y*dy)/4, 255)
			c[0], c[1], c[2] = uint8(v), uint8(v), uint8(255-v)
		case 3:
			if x%2 == 0 {
				v := uint8(r.IntN(256))
				c[0], c[1], c[2] = v, v/2, 255-v
			} else {
				copy(c, pix[3*i-3:])
			}
		case 4:
			c[0], c[1], c[2] = uint8(r.IntN(4)), uint8(r.IntN(4)), uint8(r.IntN(4))
			snap[i] = uint16(max(r.IntN(9)-6, 0))
		case 5:
			c[2] = uint8(grey)
			if r.IntN(w*h/2) == 0 {
				c[0], c[1] = 5, 9
			}
		case 6:
			v, edge := uint8(245), min(x, w-1-x)
			if y%2 == 1 {
				v = uint8(7 + min(2*edge, 3))
			} else if x < 2 {
				v = uint8(239 + 4*x)
			}
			c[0], c[1], c[2] = v, v, v
			if y%2 == 1 && x >= w-6 {
				c[0], c[1], c[2] = v+uint8(r.IntN(30)), v+uint8(r.IntN(30)), v+uint8(r.IntN(30))
			} else if y%2 == 1 && r.IntN(10) == 0 {
				c[0], c[1], c[2], snap[i] = 0, 0, 0, 1
			}
		}
	}
	return pix, snap
}

func FuzzGatherMatchesScatter(f *testing.F) {
	f.Add(uint64(1), uint8(7), uint8(5), uint8(0), true)
	f.Add(uint64(2), uint8(1), uint8(9), uint8(6), false)
	f.Add(uint64(3), uint8(40), uint8(30), uint8(3), true)
	for i := range uint8(40) {
		f.Add(uint64(i), 134+i%3*8+i/20, i*13, i/3%7, i%8 != 0)
		f.Add(uint64(i), 134+i%5*8, i*7, uint8(2), i%4 != 0)
	}
	modes := []Mode{FloydSteinberg, Atkinson, Burkes, Stucki, Sierra, SierraLite, JarvisJudiceNinke}
	f.Fuzz(func(t *testing.T, seed uint64, w8, h8, mode uint8, serpentine bool) {
		w, h := 1+int(w8)%64, 1+int(h8)%64
		r := rand.New(rand.NewPCG(seed, uint64(w*h)))
		pal := make([][3]uint8, 2+r.IntN(7))
		for i := range pal {
			pal[i] = [3]uint8{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256))}
		}
		pix := make([]byte, 3*w*h)
		for i := range pix {
			pix[i] = uint8(r.IntN(256))
		}
		var snap []uint16
		if r.IntN(2) == 0 {
			snap = make([]uint16, w*h)
			for i := range snap {
				if r.IntN(5) == 0 {
					snap[i] = uint16(1 + r.IntN(len(pal)))
				}
			}
		}
		// Step 1: Take a wide picture for the code that matches parts of a row.
		if w8 >= 128 {
			w, h = 122+int(w8), 1+int(h8)%16
			pix, snap = drawKind(r, int(h8), w, h)
			if r.IntN(3) > 0 {
				pal = mono
			}
		}
		kernel := kernels[modes[int(mode)%len(modes)]]
		got := make([]uint8, w*h)
		errorDiffusion(w, pal, kernel, serpentine)(0, got, pix, snap)
		if want := scatterDiffusion(pix, w, h, pal, snap, kernel, serpentine); !slices.Equal(got, want) {
			t.Fatalf("%dx%d, mode %d, serpentine %v: the gather differs from the scatter", w, h, int(mode)%len(modes), serpentine)
		}
	})
}

func TestGatherOrderMatchesScatter(t *testing.T) {
	for mode, kernel := range kernels {
		for _, serpentine := range []bool{false, true} {
			for _, size := range [][2]int{{1, 1}, {2, 3}, {5, 4}, {7, 6}} {
				w, h := size[0], size[1]
				want := make([][]int, w*h)
				for y := range h {
					reverse := serpentine && y%2 == 1
					for xi := range w {
						x := xi
						if reverse {
							x = w - 1 - xi
						}
						for _, k := range kernel {
							dx := k.dx
							if reverse {
								dx = -dx
							}
							if nx, ny := x+dx, y+k.dy; nx >= 0 && nx < w && ny < h {
								want[ny*w+nx] = append(want[ny*w+nx], y*w+x)
							}
						}
					}
				}
				stride := 3 * (w + 4)
				for i := range w * h {
					x, y := i%w, i/w
					var got []int
					for _, k := range gatherTaps(kernel) {
						sy := y - k.dy
						sx := x - 2 + tapOffset(sy, k.dx, stride, serpentine)%stride/3
						if sy >= 0 && sx >= 0 && sx < w {
							got = append(got, sy*w+sx)
						}
					}
					if !slices.Equal(got, want[i]) {
						t.Fatalf("mode %d, serpentine %v, %dx%d, pixel %d: gather reads %v, scatter adds %v", mode, serpentine, w, h, i, got, want[i])
					}
				}
			}
		}
	}
}

// TestRowSumsAddTapsInOrder compares the bits of each sum and error with a sum
// of one tap after the other. Another order passes the goldens.
func TestRowSumsAddTapsInOrder(t *testing.T) {
	pal := [][3]uint8{{0, 0, 0}, {255, 255, 255}, {200, 30, 30}}
	r := rand.New(rand.NewPCG(1, 2))
	noise := func(n int, scale float64) []float64 {
		v := make([]float64, n)
		for i := range v {
			v[i] = (r.Float64() - 0.5) * scale
		}
		return v
	}
	const w = 50
	stride := 3 * (w + 4)
	for mode, kernel := range kernels {
		taps := gatherTaps(kernel)
		d, early := newDiffuser(pal, kernel)
		near := len(early)
		for y := 2; y < 6; y++ {
			errs, sums := noise(3*stride, 200), make([]float64, stride+1)
			pix, want := make([]byte, 3*w), make([]float64, 3*w)
			for i := range pix {
				pix[i] = uint8(r.IntN(256))
				want[i] = float64(pix[i])
			}
			for _, k := range taps[:near] {
				for i, v := range errs[tapOffset(y-k.dy, k.dx, stride, true):][:3*w] {
					want[i] += float64(v * k.w)
				}
			}
			addTaps(sums[6:][:3*w], pix, errs, y, stride, early, true)
			if !sameBits(sums[6:][:3*w], want) {
				t.Fatalf("mode %d, row %d: addTaps adds in another order", mode, y)
			}
			cur, out := make([]float64, stride), make([]uint8, w)
			d.row(out, sums, cur, make([]uint16, w), y%2 == 1)
			line, back := make([]float64, stride), 1-2*(y%2)
			for xi := range w {
				x := xi
				if y%2 == 1 {
					x = w - 1 - xi
				}
				a := want[3*x:][:3]
				for _, k := range taps[near:] {
					for c := range a {
						a[c] += float64(line[3*(x+2-back*k.dx)+c] * k.w)
					}
				}
				_, line[3*x+6], line[3*x+7], line[3*x+8] = quantize(a[0], a[1], a[2], d.m, pal)
			}
			if !sameBits(cur, line) {
				t.Fatalf("mode %d, row %d: row adds in another order", mode, y)
			}
		}
	}
}

// FuzzFastRowsMatchPlain compares the bits of addTaps and row with and without
// AVX2. Whole errors give many values at a half, where the rounding is hard.
func FuzzFastRowsMatchPlain(f *testing.F) {
	for seed := range uint64(40) {
		f.Add(seed, uint8(seed*7), uint8(seed), uint8(seed))
	}
	modes := []Mode{FloydSteinberg, Atkinson, Burkes, Stucki, Sierra, SierraLite, JarvisJudiceNinke}
	f.Fuzz(func(t *testing.T, seed uint64, w8, mode, k uint8) {
		fast := useAVX2
		defer func() { useAVX2 = fast }()
		// Step 1: Make a palette, and rows of pixels, errors and inks.
		r := rand.New(rand.NewPCG(seed, uint64(w8)))
		pal := make([][3]uint8, 2+k%5)
		for i := range pal {
			pal[i] = [3]uint8{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256))}
		}
		w := 1 + int(w8)
		stride := 3 * (w + 4)
		pix, snap, errs := make([]byte, 3*w), make([]uint16, w), make([]float64, 3*stride)
		for i := range pix {
			pix[i] = uint8(r.IntN(256))
		}
		for i := range snap {
			if r.IntN(9) == 0 {
				snap[i] = uint16(1 + r.IntN(len(pal)))
			}
		}
		for i := range errs {
			errs[i] = float64(r.IntN(511) - 255)
			if seed%2 == 0 {
				errs[i] += r.Float64()
			}
		}
		// Step 2: Match each row in the two ways, in both directions.
		kernel := kernels[modes[int(mode)%len(modes)]]
		for y := 2; y < 6; y++ {
			var sums, line [2][]float64
			var out [2][]uint8
			for i := range sums {
				useAVX2 = fast && i == 1
				d, early := newDiffuser(pal, kernel)
				sums[i], line[i], out[i] = make([]float64, stride+1), make([]float64, stride), make([]uint8, w)
				addTaps(sums[i][6:][:3*w], pix, errs, y, stride, early, true)
				d.row(out[i], sums[i], line[i], snap, y%2 == 1)
			}
			if !sameBits(sums[0], sums[1]) {
				t.Fatalf("width %d, row %d: the sums differ", w, y)
			}
			if !sameBits(line[0], line[1]) || !slices.Equal(out[0], out[1]) {
				t.Fatalf("width %d, %d entries, row %d: the rows differ", w, len(pal), y)
			}
		}
	})
}

// sameBits reports whether a and b hold the same bits.
func sameBits(a, b []float64) bool {
	return slices.EqualFunc(a, b, func(x, y float64) bool { return math.Float64bits(x) == math.Float64bits(y) })
}

package dither

import (
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestMatcherAllColors(t *testing.T) {
	files, err := filepath.Glob("../palettes/files/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no palettes: %v", err)
	}
	type check struct {
		plab  []oklab
		ms    [2]*matcher
		wrong [2]atomic.Int64
	}
	checks := make([]check, len(files))
	for i, fn := range files {
		data, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		p, err := LoadPalette(data)
		if err != nil {
			t.Fatal(err)
		}
		plab := paletteLab(p.srgb)
		checks[i].plab, checks[i].ms = plab, [2]*matcher{newMatcher(plab, 0), newMatcher(plab, 1<<24)}
	}
	// Step 1: Get the Oklab colour of each input one time for all palettes.
	var wg sync.WaitGroup
	for r := range 256 {
		wg.Go(func() {
			var px [256]oklab
			for g := range 256 {
				rgb := [3]uint8{uint8(r), uint8(g), 0}
				for b := range px {
					rgb[2] = uint8(b)
					px[b] = rgbToOklab(linearRGB(rgb))
				}
				// Step 2: Compare each matcher with the full search.
				for i := range checks {
					c := &checks[i]
					for b := range px {
						rgb[2] = uint8(b)
						want := nearest(px[b], c.plab)
						for k, m := range c.ms {
							if m.nearest(rgb[0], rgb[1], rgb[2]) != want {
								c.wrong[k].Add(1)
							}
						}
					}
				}
			}
		})
	}
	wg.Wait()
	for i := range checks {
		for k, mode := range [2]string{"no table", "block table"} {
			if n := checks[i].wrong[k].Load(); n != 0 {
				t.Errorf("%s, %s: %d of 2^24 colors differ from the full search", filepath.Base(files[i]), mode, n)
			}
		}
	}
}

func FuzzMatcherRandomPalette(f *testing.F) {
	f.Add(uint64(1), uint8(2))
	f.Add(uint64(7), uint8(16))
	f.Add(uint64(9), uint8(40))
	f.Add(uint64(3), uint8(254))
	f.Fuzz(func(t *testing.T, seed uint64, k uint8) {
		r := rand.New(rand.NewPCG(seed, uint64(k)))
		pal := make([][3]uint8, 2+int(k)%255)
		for i := range pal {
			pal[i] = [3]uint8{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256))}
			if i > 0 && r.IntN(8) == 0 {
				pal[i] = pal[r.IntN(i)]
			}
		}
		plab := paletteLab(pal)
		for _, pixels := range []int{0, 1 << 24} {
			m := newMatcher(plab, pixels)
			for range 1 << 13 {
				rgb := [3]uint8{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256))}
				if got, want := m.nearest(rgb[0], rgb[1], rgb[2]), nearest(rgbToOklab(linearRGB(rgb)), plab); got != want {
					t.Fatalf("palette %v, %d pixels, color %v: matcher %d, full search %d", pal, pixels, rgb, got, want)
				}
			}
		}
	})
}

func FuzzMatcherLinearInput(f *testing.F) {
	f.Add(uint64(1), uint8(2))
	f.Add(uint64(5), uint8(16))
	f.Add(uint64(8), uint8(60))
	f.Fuzz(func(t *testing.T, seed uint64, k uint8) {
		r := rand.New(rand.NewPCG(seed, uint64(k)))
		pal := make([][3]uint8, 2+int(k)%63)
		for i := range pal {
			pal[i] = [3]uint8{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256))}
		}
		plab := paletteLab(pal)
		value := func() float64 {
			switch r.IntN(3) {
			case 0:
				return r.Float64()
			case 1:
				return srgbLUT[gridByte(r.IntN(blockSide+1))]
			}
			return srgbFractionToLinear(clamp(float64(r.IntN(256))/255.0+bayer4[r.IntN(4)][r.IntN(4)], 0, 1))
		}
		for _, pixels := range []int{0, 1 << 24} {
			m := newMatcher(plab, pixels)
			for range 1 << 12 {
				c := [3]float64{value(), value(), value()}
				got := m.nearestAt(c[0], c[1], c[2], int(linearBlock(c[0])), int(linearBlock(c[1])), int(linearBlock(c[2])))
				if want := nearest(rgbToOklab(c), plab); got != want {
					t.Fatalf("palette %v, %d pixels, linear %v: matcher %d, full search %d", pal, pixels, c, got, want)
				}
			}
		}
	})
}

func nearest(px oklab, pal []oklab) int {
	best, bestDist := 0, math.Inf(1)
	const wabSq = wab * wab
	for i, p := range pal {
		dl, da, db := px.l-p.l, px.a-p.a, px.b-p.b
		d := float64(dl*dl) + float64(wabSq*(float64(da*da)+float64(db*db)))
		if d < bestDist {
			best, bestDist = i, d
		}
	}
	return best
}

func TestRootAndPairBoundsHoldTheBox(t *testing.T) {
	m := newMatcher(paletteLab([][3]uint8{{0, 0, 0}, {255, 255, 255}, {200, 30, 30}, {230, 200, 20}}), 0)
	r := rand.New(rand.NewPCG(1, 2))
	const side = blockSide + 1
	for range 2000 {
		i, j, k := r.IntN(blockSide), r.IntN(blockSide), r.IntN(blockSide)
		fa, fb := &m.corner[(i*side+j)*side+k], &m.corner[((i+1)*side+j+1)*side+k+1]
		lo, hi := m.box(i, j, k, 1)
		for c := range 3 {
			x := fa.lms[c] + r.Float64()*(fb.lms[c]-fa.lms[c])
			if l, h := rootBounds(x, fa, fb, c); l > libmCbrt(x)+boundSlack || h < libmCbrt(x)-boundSlack {
				t.Fatalf("block %d %d %d: cube root %v of %v is not in %v to %v", i, j, k, libmCbrt(x), x, l, h)
			}
		}
		p := &m.pair[r.IntN(len(m.pair))]
		want := math.Inf(1)
		for corner := range 8 {
			v := p.b
			for c := range 3 {
				root := lo[c]
				if corner>>c&1 != 0 {
					root = hi[c]
				}
				v += (p.pos[c] + p.neg[c]) * root
			}
			want = min(want, v)
		}
		if got := p.min(lo, hi); math.Abs(got-want) > 1e-9 {
			t.Fatalf("block %d %d %d: min %v, lowest corner %v", i, j, k, got, want)
		}
	}
}

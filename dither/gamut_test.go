package dither

import (
	"math"
	"math/rand/v2"
	"testing"
)

// gamutCompressFull is the search over all edges that gamutCompress replaced.
func gamutCompressFull(px [][3]float64, pal [][3]float64, strength float64) {
	labs := make([][3]float64, len(pal))
	for i, c := range pal {
		o := rgbToOklab(c)
		labs[i] = [3]float64{o.l, o.a, o.b}
	}
	for i, c := range px {
		o := rgbToOklab(c)
		p := [3]float64{o.l, o.a, o.b}
		bestD, target := math.Inf(1), c
		for a := range pal {
			for b := a + 1; b < len(pal); b++ {
				t := 0.0
				ed := sub3(labs[b], labs[a])
				if l2 := dot3(ed, ed); !(l2 < 1e-10) {
					t = clamp(dot3(sub3(p, labs[a]), ed)/l2, 0, 1)
				}
				d := sub3(p, lerp3(labs[a], labs[b], t))
				if dd := dot3(d, d); dd < bestD {
					bestD, target = dd, lerp3(pal[a], pal[b], t)
				}
			}
		}
		s := clamp((math.Sqrt(bestD)-gamutLo)/(gamutHi-gamutLo), 0, 1)
		blend := float64(float64(s*s)*(3.0-float64(2.0*s))) * strength
		for k := range c {
			px[i][k] = clamp(c[k]+float64(blend*(target[k]-c[k])), 0, 1)
		}
	}
}

func TestGamutCompressMatchesFullSearch(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for round := range 200 {
		pal := make([][3]float64, 2+r.IntN(6))
		for i := range pal {
			pal[i] = [3]float64{r.Float64(), r.Float64(), r.Float64()}
		}
		if round%10 == 0 {
			pal = append(pal, pal[0])
		}
		px := make([][3]float64, 500)
		for i := range px {
			px[i] = [3]float64{r.Float64()*1.2 - 0.1, r.Float64()*1.2 - 0.1, r.Float64()*1.2 - 0.1}
		}
		px[0] = pal[0]
		want := append([][3]float64(nil), px...)
		strength := r.Float64()
		gamutCompress(px, pal, strength)
		gamutCompressFull(want, pal, strength)
		for i := range px {
			for k := range 3 {
				if math.Float64bits(px[i][k]) != math.Float64bits(want[i][k]) {
					t.Fatalf("round %d pixel %d: got %v, want %v", round, i, px[i], want[i])
				}
			}
		}
	}
}

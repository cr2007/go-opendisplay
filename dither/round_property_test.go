package dither

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestRoundByteMatchesRound(t *testing.T) {
	for k := range 256 {
		for _, c := range []float64{float64(k), float64(k) + 0.5} {
			for _, s := range []float64{math.Nextafter(c, -1), c, math.Nextafter(c, 300)} {
				if s < 0 || s > 255 {
					continue
				}
				if got, want := roundByte(s), uint8(math.Round(s)); got != want {
					t.Fatalf("roundByte(%v) = %d, math.Round gives %d", s, got, want)
				}
			}
		}
	}
}

// TestRowRoundsAsRoundByte gives row, with and without AVX2, values next to a
// half where the bytes below and above have different entries.
func TestRowRoundsAsRoundByte(t *testing.T) {
	defer func(fast bool) { useAVX2 = fast }(useAVX2)
	r := rand.New(rand.NewPCG(5, 6))
	tried := 0
	for range 300 {
		pal := make([][3]uint8, 2+r.IntN(3))
		for i := range pal {
			pal[i] = [3]uint8{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256))}
		}
		d, _ := newDiffuser(pal, kernels[Burkes])
		g, b := uint8(r.IntN(256)), uint8(r.IntN(256))
		for v := range 255 {
			if d.m.nearest(uint8(v), g, b) == d.m.nearest(uint8(v+1), g, b) {
				continue
			}
			tried++
			x := float64(v) + 0.5
			for range 4 {
				x = math.Nextafter(x, 0)
			}
			for range 9 {
				want := d.m.nearest(roundByte(x), g, b)
				for _, fast := range [2]bool{false, useAVX2} {
					useAVX2 = fast
					sums, out := make([]float64, 16), make([]uint8, 1)
					sums[6], sums[7], sums[8] = x, float64(g), float64(b)
					d.row(out, sums, make([]float64, 15), make([]uint16, 1), false)
					if int(out[0]) != want {
						t.Fatalf("palette %v, color %v %d %d, AVX2 %v: entry %d, want %d", pal, x, g, b, fast, out[0], want)
					}
				}
				x = math.Nextafter(x, 256)
			}
		}
	}
	if tried < 100 {
		t.Fatalf("only %d edges", tried)
	}
}

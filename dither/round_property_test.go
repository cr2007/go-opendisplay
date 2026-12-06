package dither

import (
	"math"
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

package dither

import (
	"math/rand/v2"
	"slices"
	"testing"
)

func snapScan(pix []byte, p Palette) []uint16 {
	if !slices.ContainsFunc(p.entries, paletteEntry.isInk) {
		return nil
	}
	mask := make([]uint16, len(pix)/3)
	for i := range mask {
		c := [3]uint8{pix[3*i], pix[3*i+1], pix[3*i+2]}
		for k, e := range p.entries {
			if e.isInk() && e.nominal == c {
				mask[i] = uint16(k) + 1
				break
			}
		}
	}
	return mask
}

func FuzzSnapMaskMatchesScan(f *testing.F) {
	f.Add(uint64(1), uint16(4))
	f.Add(uint64(2), uint16(70))
	f.Add(uint64(3), uint16(256))
	f.Fuzz(func(t *testing.T, seed uint64, n uint16) {
		r := rand.New(rand.NewPCG(seed, uint64(n)))
		entries := make([]paletteEntry, 2+int(n)%255)
		used := map[[3]uint8]bool{}
		var inks [][3]uint8
		for i := range entries {
			entries[i].appearance = lab{50, 0, 0}
			c := [3]uint8{uint8(r.IntN(4) * 85), uint8(r.IntN(256)), uint8(r.IntN(4) * 85)}
			if r.IntN(3) == 0 || used[c] {
				continue
			}
			used[c] = true
			entries[i].name, entries[i].nominal = string(rune('a'+i%26))+string(rune('A'+i/26)), c
			inks = append(inks, c)
		}
		p, err := newPalette(entries)
		if err != nil {
			t.Fatal(err)
		}
		pix := make([]byte, 3*512)
		for i := range 512 {
			c := [3]uint8{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256))}
			if len(inks) > 0 && r.IntN(2) == 0 {
				c = inks[r.IntN(len(inks))]
				if r.IntN(3) == 0 {
					c[r.IntN(3)] ^= 1 << r.IntN(8)
				}
			}
			copy(pix[3*i:], c[:])
		}
		if got, want := snapMask(pix, p), snapScan(pix, p); !slices.Equal(got, want) || (got == nil) != (want == nil) {
			t.Fatalf("%d entries, %d inks: snapMask differs from the scan of every ink", len(entries), len(inks))
		}
	})
}

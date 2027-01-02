package imaging

import (
	"bytes"
	"image"
	"math/rand/v2"
	"testing"

	"github.com/cr2007/go-opendisplay/config"
)

// plainPack packs the columns x0 to x1 of p one pixel at a time.
func plainPack(p *image.Paletted, x0, x1, bpp int, code func(v uint8) uint8) (out []byte) {
	for y := range p.Rect.Dy() {
		line := make([]byte, ((x1-x0)*bpp+7)/8)
		for x := range x1 - x0 {
			bit := x * bpp
			line[bit/8] |= code(p.ColorIndexAt(p.Rect.Min.X+x0+x, p.Rect.Min.Y+y)) << (8 - bpp - bit%8)
		}
		out = append(out, line...)
	}
	return out
}

func FuzzEncoders(f *testing.F) {
	for w := range uint8(19) {
		f.Add(w, uint8(3), w%4, uint64(w))
		f.Add(13*w, uint8(3), 128+w, uint64(w))
	}
	f.Fuzz(func(t *testing.T, wb, hb, at uint8, seed uint64) {
		r := rand.New(rand.NewPCG(seed, 2))
		w, h := int(wb), int(hb%16)
		big := image.NewPaletted(image.Rect(0, 0, w+5, h+5), nil)
		entries := make([]uint16, 256)
		for i := range big.Pix {
			big.Pix[i] = uint8(r.Uint32())
			if at >= 128 {
				big.Pix[i] &= 15
			}
		}
		for i := range entries {
			entries[i] = uint16(r.Uint32())
		}
		x := int(at % 5)
		p := big.SubImage(image.Rect(x, 2, x+w, 2+h)).(*image.Paletted)
		four := [4]uint8{2, 0, 3, 1}
		white := func(v uint8) uint8 { return uint8(btoi(v > 0)) }
		ink := func(v uint8) uint8 { return bwgbryLUT[v&15] }
		want1, want2 := plainPack(p, 0, w, 1, func(v uint8) uint8 { return four[v&3] & 1 }), plainPack(p, 0, w, 1, func(v uint8) uint8 { return four[v&3] >> 1 })
		got1, got2 := EncodeGray4Bitplanes(p, four)
		passes, err := EncodeMultipass(p, entries, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			name      string
			got, want []byte
		}{
			{"1 bit", Encode1bpp(p), plainPack(p, 0, w, 1, white)},
			{"2 bits", Encode2bpp(p, nil), plainPack(p, 0, w, 2, func(v uint8) uint8 { return v & 3 })},
			{"2 bits with codes", Encode2bpp(p, &four), plainPack(p, 0, w, 2, func(v uint8) uint8 { return four[v&3] })},
			{"4 bits", Encode4bpp(p, false, false), plainPack(p, 0, w, 4, func(v uint8) uint8 { return v & 15 })},
			{"two halves", Encode4bpp(p, true, true), append(plainPack(p, 0, w/2, 4, ink), plainPack(p, w/2, w/2*2, 4, ink)...)},
			{"gray plane 0", got1, want1},
			{"gray plane 1", got2, want2},
			{"two passes", passes, append(plainPack(p, 0, w, 2, func(v uint8) uint8 { return config.PassCode(entries[v], 0) }),
				plainPack(p, 0, w, 2, func(v uint8) uint8 { return config.PassCode(entries[v], 1) })...)},
		} {
			if !bytes.Equal(c.got, c.want) {
				t.Fatalf("%s, %dx%d: got %x, want %x", c.name, w, h, c.got, c.want)
			}
		}
	})
}

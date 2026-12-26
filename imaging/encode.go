package imaging

import (
	"fmt"
	"image"

	"github.com/cr2007/go-opendisplay/config"
)

// ColorScheme is the firmware color_scheme wire value.
type ColorScheme int

// ColorScheme values, as in py-opendisplay models.enums.ColorScheme.
const (
	SchemeMono        ColorScheme = 0
	SchemeBWR         ColorScheme = 1
	SchemeBWY         ColorScheme = 2
	SchemeBWRY        ColorScheme = 3
	SchemeBWGBRY      ColorScheme = 4
	SchemeGray4       ColorScheme = 5
	SchemeGray16      ColorScheme = 6
	SchemeSevenColor  ColorScheme = 7
	SchemeBWGBRYSplit ColorScheme = 8
)

// SchemeBWRY16 is the multi-pass scheme: 2 bpp per pass.
const SchemeBWRY16 ColorScheme = 10

// MaxPasses is the pass limit of a calibration entry's 16-bit code field.
const MaxPasses = config.MaxPasses

var bwgbryLUT = [16]uint8{0, 1, 2, 3, 5, 6}

func rows(p *image.Paletted, f func(row []uint8)) {
	w := p.Rect.Dx()
	for y := p.Rect.Min.Y; y < p.Rect.Max.Y; y++ {
		i := p.PixOffset(p.Rect.Min.X, y)
		f(p.Pix[i : i+w])
	}
}

// packRows gives each row of p and its zeroed stride-byte line of one output
// buffer to pack, and returns the buffer.
func packRows(p *image.Paletted, stride int, pack func(row []uint8, line []byte)) []byte {
	out := make([]byte, stride*p.Rect.Dy())
	i := 0
	rows(p, func(row []uint8) {
		pack(row, out[i:i+stride])
		i += stride
	})
	return out
}

// packBits packs p at 1 bit per pixel, MSB first, with each row padded to a
// byte. A pixel is 1 when bit gives true.
func packBits(p *image.Paletted, bit func(v uint8) bool) []byte {
	return packRows(p, (p.Rect.Dx()+7)/8, func(row []uint8, line []byte) {
		for x, v := range row {
			if bit(v) {
				line[x/8] |= 0x80 >> (x % 8)
			}
		}
	})
}

// Encode1bpp packs 8 pixels per byte, MSB first. A non-zero index is white (1).
func Encode1bpp(p *image.Paletted) []byte {
	return packBits(p, func(v uint8) bool { return v > 0 })
}

// Encode2bpp packs 4 pixels per byte, MSB first. codes maps index to the
// stored 2-bit code. A nil codes table is the identity.
func Encode2bpp(p *image.Paletted, codes *[4]uint8) []byte {
	return packRows(p, (p.Rect.Dx()+3)/4, func(row []uint8, line []byte) {
		for x, v := range row {
			c := v & 3
			if codes != nil {
				c = codes[c]
			}
			line[x/4] |= c << (6 - 2*(x%4))
		}
	})
}

// Encode4bpp packs 2 pixels per byte, high nibble first. bwgbry applies the
// Spectra 6 remap. halfPlanes emits the left half plane (all rows), then the
// right half plane; it leaves out the last column of an odd width.
func Encode4bpp(p *image.Paletted, bwgbry, halfPlanes bool) []byte {
	w := p.Rect.Dx()
	pack := func(x0, x1 int) []byte {
		return packRows(p, (x1-x0+1)/2, func(row []uint8, line []byte) {
			for x, v := range row[x0:x1] {
				v &= 0x0F
				if bwgbry {
					v = bwgbryLUT[v]
				}
				line[x/2] |= v << (4 - 4*(x%2))
			}
		})
	}
	if halfPlanes {
		return append(pack(0, w/2), pack(w/2, w/2*2)...)
	}
	return pack(0, w)
}

// EncodeBitplanes encodes a BWR or BWY image to the BW plane and the
// accent plane. Red sets both planes; yellow sets only the accent plane.
func EncodeBitplanes(p *image.Paletted, scheme ColorScheme) (plane1, plane2 []byte, err error) {
	switch scheme {
	case SchemeBWR:
		plane1 = packBits(p, func(v uint8) bool { return v == 1 || v == 2 })
	case SchemeBWY:
		plane1 = packBits(p, func(v uint8) bool { return v == 1 })
	default:
		return nil, nil, fmt.Errorf("imaging: bitplane encoding supports only BWR and BWY, not scheme %d", scheme)
	}
	return plane1, packBits(p, func(v uint8) bool { return v == 2 }), nil
}

// EncodeGray4Bitplanes maps each 4-gray level through grayCodes and splits
// the 2-bit code into plane0 (bit 0) and plane1 (bit 1).
func EncodeGray4Bitplanes(p *image.Paletted, grayCodes [4]uint8) (plane0, plane1 []byte) {
	plane0 = packBits(p, func(v uint8) bool { return grayCodes[v&3]&1 != 0 })
	plane1 = packBits(p, func(v uint8) bool { return grayCodes[v&3]&2 != 0 })
	return plane0, plane1
}

// EncodeImage encodes p for the single-plane schemes (encode_image).
func EncodeImage(p *image.Paletted, scheme ColorScheme) ([]byte, error) {
	switch scheme {
	case SchemeMono:
		return Encode1bpp(p), nil
	case SchemeBWRY:
		return Encode2bpp(p, nil), nil
	case SchemeBWGBRY:
		return Encode4bpp(p, true, false), nil
	case SchemeGray16, SchemeSevenColor:
		return Encode4bpp(p, false, false), nil
	case SchemeBWGBRYSplit:
		if half := p.Rect.Dx() / 2; half == 0 || half%2 != 0 {
			return nil, fmt.Errorf("imaging: a panel of two halves needs an even count of columns in each half, not %d", half)
		}
		return Encode4bpp(p, true, true), nil
	case SchemeBWR, SchemeBWY:
		return nil, fmt.Errorf("imaging: scheme %d needs EncodeBitplanes", scheme)
	case SchemeGray4:
		return nil, fmt.Errorf("imaging: scheme %d needs EncodeGray4Bitplanes", scheme)
	}
	return nil, fmt.Errorf("imaging: unsupported color scheme %d", scheme)
}

// EncodeFrame is the encode step of prepare_image for any single-pass scheme.
// bwryCodes is used for BWRY (nil means identity) and grayCodes for 4-gray.
func EncodeFrame(p *image.Paletted, scheme ColorScheme, bwryCodes *[4]uint8, grayCodes [4]uint8) ([]byte, error) {
	switch scheme {
	case SchemeBWR, SchemeBWY:
		a, b, err := EncodeBitplanes(p, scheme)
		return append(a, b...), err
	case SchemeGray4:
		a, b := EncodeGray4Bitplanes(p, grayCodes)
		return append(a, b...), nil
	case SchemeBWRY:
		return Encode2bpp(p, bwryCodes), nil
	}
	return EncodeImage(p, scheme)
}

// EncodeMultipass encodes palette indices into passes concatenated 2 bpp
// frames. entryCodes holds the packed codes of each calibration entry; pass
// i uses bits [2i+1:2i].
func EncodeMultipass(p *image.Paletted, entryCodes []uint16, passes int) ([]byte, error) {
	if passes < 1 || passes > MaxPasses {
		return nil, fmt.Errorf("imaging: a drive mode has 1 to %d passes, not %d", MaxPasses, passes)
	}
	maxIdx := -1
	rows(p, func(row []uint8) {
		for _, v := range row {
			maxIdx = max(maxIdx, int(v))
		}
	})
	if maxIdx >= len(entryCodes) {
		return nil, fmt.Errorf("imaging: palette index %d is outside the %d-color palette", maxIdx, len(entryCodes))
	}
	var out []byte
	codes := image.NewPaletted(p.Rect, nil)
	for pass := range passes {
		for y := p.Rect.Min.Y; y < p.Rect.Max.Y; y++ {
			for x := p.Rect.Min.X; x < p.Rect.Max.X; x++ {
				codes.SetColorIndex(x, y, config.PassCode(entryCodes[p.ColorIndexAt(x, y)], pass))
			}
		}
		out = append(out, Encode2bpp(codes, nil)...)
	}
	return out, nil
}

package imaging

import (
	"encoding/binary"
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

// packRows packs the columns x0 to x1 of p at bpp bits per pixel, MSB first,
// with each row padded to a byte. code gives the bits of an index.
func packRows(p *image.Paletted, x0, x1, bpp int, code func(v uint8) uint8) []byte {
	// Step 1: Look up the code of each index once.
	var codes [256]uint32
	for v := range codes {
		codes[v] = uint32(code(uint8(v)))
	}
	// Step 2: Pack 8 pixels at a time. Each write has 4 bytes, or 8 in packFast.
	const spare = 8
	stride := ((x1-x0)*bpp + 7) / 8
	out := make([]byte, stride*p.Rect.Dy()+spare)
	s := bpp & 7
	for y := range p.Rect.Dy() {
		row, line := p.Pix[y*p.Stride:][x0:x1], out[y*stride:]
		n := packFast(line, row, &codes, bpp)
		row, line = row[n:], line[n/8*bpp:]
		for ; len(row) >= 8; row, line = row[8:], line[bpp:] {
			a, b := codes[row[0]]<<s|codes[row[1]], codes[row[2]]<<s|codes[row[3]]
			c, d := codes[row[4]]<<s|codes[row[5]], codes[row[6]]<<s|codes[row[7]]
			word := (a<<(2*s&31)|b)<<(4*s&31) | c<<(2*s&31) | d
			binary.BigEndian.PutUint32(line, word<<(-8*s&31))
		}
		// Step 2.1: Pack the last 0 to 7 pixels.
		var word uint32
		for x, v := range row {
			word |= codes[v] << (32 - s*(x+1))
		}
		binary.BigEndian.PutUint32(line, word)
	}
	return out[:len(out)-spare]
}

// packBits packs p at 1 bit per pixel. A pixel is 1 when bit gives true.
func packBits(p *image.Paletted, bit func(v uint8) bool) []byte {
	return packRows(p, 0, p.Rect.Dx(), 1, func(v uint8) uint8 { return uint8(btoi(bit(v))) })
}

// Encode1bpp packs 8 pixels per byte, MSB first. A non-zero index is white (1).
func Encode1bpp(p *image.Paletted) []byte {
	return packBits(p, func(v uint8) bool { return v > 0 })
}

// Encode2bpp packs 4 pixels per byte, MSB first. codes maps index to the
// stored 2-bit code. A nil codes table is the identity.
func Encode2bpp(p *image.Paletted, codes *[4]uint8) []byte {
	if codes == nil {
		codes = &[4]uint8{0, 1, 2, 3}
	}
	return packRows(p, 0, p.Rect.Dx(), 2, func(v uint8) uint8 { return codes[v&3] & 3 })
}

// Encode4bpp packs 2 pixels per byte, high nibble first. bwgbry applies the
// Spectra 6 remap. halfPlanes emits the left half plane (all rows), then the
// right half plane; it leaves out the last column of an odd width.
func Encode4bpp(p *image.Paletted, bwgbry, halfPlanes bool) []byte {
	w := p.Rect.Dx()
	code := func(v uint8) uint8 {
		if bwgbry {
			return bwgbryLUT[v&0x0F]
		}
		return v & 0x0F
	}
	if halfPlanes {
		return append(packRows(p, 0, w/2, 4, code), packRows(p, w/2, w/2*2, 4, code)...)
	}
	return packRows(p, 0, w, 4, code)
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
	for pass := range passes {
		out = append(out, packRows(p, 0, p.Rect.Dx(), 2, func(v uint8) uint8 {
			if int(v) >= len(entryCodes) {
				return 0
			}
			return config.PassCode(entryCodes[v], pass)
		})...)
	}
	return out, nil
}

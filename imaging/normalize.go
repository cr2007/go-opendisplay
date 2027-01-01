package imaging

import (
	"encoding/binary"
	"image"
	"image/color"
)

// opaque reports if each pixel of m has alpha 255.
func opaque(m *image.RGBA) bool {
	if m.Rect.Empty() {
		return true
	}
	const alphas = 0xff000000ff000000
	w := 4 * m.Rect.Dx()
	for y := range m.Rect.Dy() {
		row := m.Pix[y*m.Stride:][:w]
		for ; len(row) >= 32; row = row[32:] {
			all := binary.LittleEndian.Uint64(row) & binary.LittleEndian.Uint64(row[8:]) &
				binary.LittleEndian.Uint64(row[16:]) & binary.LittleEndian.Uint64(row[24:])
			if all&alphas != alphas {
				return false
			}
		}
		for i := 3; i < len(row); i += 4 {
			if row[i] != 255 {
				return false
			}
		}
	}
	return true
}

// onWhite puts the NRGBA pixel p on white, with the result of Pillow
// Image.alpha_composite. The first byte of a pixel is the low byte of p.
func onWhite(p uint32) uint32 {
	const ones = 0x0001000100010001
	a := uint64(p >> 24)
	v := uint64(p | 0xff000000)
	v = (v|v<<24)&(255*ones)*a + (255*(255-a)+128)*ones
	v = (v + v>>8&(255*ones)) >> 8 & (255 * ones)
	return uint32(v | v>>24)
}

// colorOnWhite gives c on white, as onWhite does.
func colorOnWhite(c color.Color) uint32 {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	return onWhite(uint32(n.A)<<24 | uint32(n.B)<<16 | uint32(n.G)<<8 | uint32(n.R))
}

// fromNRGBA fills out with src on white.
func fromNRGBA(out *image.RGBA, src *image.NRGBA) {
	const alphas = 0xff000000ff000000
	w := 4 * out.Rect.Dx()
	for y := range out.Rect.Dy() {
		s, d := src.Pix[y*src.Stride:][:w], out.Pix[y*out.Stride:][:w]
		for ; len(s) >= 8 && len(d) >= 8; s, d = s[8:], d[8:] {
			p := binary.LittleEndian.Uint64(s)
			if p&alphas != alphas {
				p = uint64(onWhite(uint32(p))) | uint64(onWhite(uint32(p>>32)))<<32
			}
			binary.LittleEndian.PutUint64(d, p)
		}
		if len(s) > 0 {
			binary.LittleEndian.PutUint32(d, onWhite(binary.LittleEndian.Uint32(s)))
		}
	}
}

// fromPaletted fills out with src on white. It converts a palette entry at its
// first pixel.
func fromPaletted(out *image.RGBA, src *image.Paletted) {
	var known [256]uint32
	w := out.Rect.Dx()
	for y := range out.Rect.Dy() {
		line := out.Pix[y*out.Stride:][:4*w]
		for x, v := range src.Pix[y*src.Stride:][:w] {
			if known[v] == 0 {
				known[v] = colorOnWhite(src.Palette[v])
			}
			binary.LittleEndian.PutUint32(line[4*x:], known[v])
		}
	}
}

// fromYCbCr fills out with src, with the integer math of color.YCbCrToRGB. It
// gives false, and does nothing, for a layout that it does not know.
func fromYCbCr(out *image.RGBA, src *image.YCbCr) bool {
	b := src.Rect
	w, cw := b.Dx(), b.Dx()
	switch src.SubsampleRatio {
	case image.YCbCrSubsampleRatio444:
	case image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio420:
		if b.Min.X < 0 || b.Min.X%2 != 0 {
			return false
		}
		cw = (w + 1) / 2
	default:
		return false
	}
	for y := range b.Dy() {
		yi, ci := src.YOffset(b.Min.X, b.Min.Y+y), src.COffset(b.Min.X, b.Min.Y+y)
		ycbcrRow(out.Pix[y*out.Stride:][:4*w], src.Y[yi:][:w], src.Cb[ci:][:cw], src.Cr[ci:][:cw])
	}
	return true
}

// ycbcrPixels writes the pixels of y to dst as RGBA. cb and cr have one value
// for each pixel, or one for two pixels.
func ycbcrPixels(dst, y, cb, cr []byte) {
	half := 0
	if len(cb) < len(y) {
		half = 1
	}
	var r, g, b int32
	for x, v := range y {
		if x&half == 0 {
			u, v := int32(cb[x>>half])-128, int32(cr[x>>half])-128
			r, g, b = 256<<16+91881*v, 256<<16-22554*u-46802*v, 256<<16+116130*u
		}
		l := int32(v) * 0x10101
		binary.LittleEndian.PutUint32(dst[4*x:], 255<<24|uint32(clipped[(l+b)>>16&1023])<<16|
			uint32(clipped[(l+g)>>16&1023])<<8|uint32(clipped[(l+r)>>16&1023]))
	}
}

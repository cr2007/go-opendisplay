package imaging

import (
	"encoding/binary"
	"image"
	"image/color"
	"slices"
)

// opaque reports if each pixel of m has alpha 255.
func opaque(m *image.RGBA) bool {
	if m.Rect.Empty() {
		return true
	}
	w := 4 * m.Rect.Dx()
	for y := range m.Rect.Dy() {
		if !opaqueRow(m.Pix[y*m.Stride:][:w]) {
			return false
		}
	}
	return true
}

// opaqueRow reports if each RGBA pixel of row has alpha 255.
func opaqueRow(row []byte) bool {
	for ; len(row) >= 32; row = row[32:] {
		all := row[3] & row[7] & row[11] & row[15] & row[19] & row[23] & row[27] & row[31]
		if all != 255 {
			return false
		}
	}
	for i := 3; i < len(row); i += 4 {
		if row[i] != 255 {
			return false
		}
	}
	return true
}

type picture struct {
	w, h int
	turn Rotation
	src  image.Image
	raw  bool
	row  func(buf []byte, y int) []byte
}

// pixels gives the rows of m as they are: each row is a part of m. The source image has
// its first pixel at 0,0, also when m is a part of an image.
func pixels(m *image.RGBA) picture {
	w, h, pix := m.Rect.Dx(), m.Rect.Dy(), slices.Clip(m.Pix)
	row := func(_ []byte, y int) []byte { return pix[y*m.Stride:][:4*w] }
	src := &image.RGBA{Pix: pix, Stride: m.Stride, Rect: image.Rect(0, 0, w, h)}
	return picture{w: w, h: h, src: src, raw: true, row: row}
}

// pictureOf gives the rows of src as Normalize gives them: a part of src, or buf with
// the converted pixels. It reports false for an image with no fast way to read a row.
func pictureOf(src image.Image) (picture, bool) {
	p := picture{w: src.Bounds().Dx(), h: src.Bounds().Dy(), src: src}
	switch s := src.(type) {
	case *image.RGBA:
		pix := slices.Clip(s.Pix)
		p.row = func(buf []byte, y int) []byte { return rgbaRow(buf, pix[y*s.Stride:][:4*p.w]) }
	case *image.NRGBA:
		pix := slices.Clip(s.Pix)
		p.row = func(buf []byte, y int) []byte { return nrgbaRow(buf, pix[y*s.Stride:][:4*p.w]) }
	case *image.YCbCr:
		p.row = ycbcrRows(s)
	}
	return p, p.row != nil
}

// size gives the size of p after its turn.
func (p picture) size() (w, h int) {
	if p.turn%180 != 0 {
		return p.h, p.w
	}
	return p.w, p.h
}

// buffer gives the space that pair needs.
func (p picture) buffer() []byte {
	if p.raw {
		return nil
	}
	return make([]byte, 8*p.w)
}

// pair gives the rows y and z.
func (p picture) pair(buf []byte, y, z int) (a, b []byte) {
	return p.row(buf[:len(buf)/2], y), p.row(buf[len(buf)/2:], z)
}

// copyTo fills out with the pixels of p from x0, y0 on, after its turn.
func (p picture) copyTo(out *image.RGBA, x0, y0 int) {
	if p.turn != Rotate0 {
		turned, _ := Rotate(p.whole(), p.turn)
		p = pixels(turned)
	}
	buf := p.buffer()
	for y := range out.Rect.Dy() {
		copy(out.Pix[y*out.Stride:][:4*out.Rect.Dx()], p.row(buf, y0+y)[4*x0:])
	}
}

// whole gives all pixels of p in one image, before its turn.
func (p picture) whole() *image.RGBA {
	if p.raw {
		return p.src.(*image.RGBA)
	}
	return Normalize(p.src)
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

// rgbaRow gives the pixels of s on white: s itself when it is opaque, else buf.
func rgbaRow(buf, s []byte) []byte {
	if opaqueRow(s) {
		return s
	}
	for i := 0; i < len(s); i += 4 {
		binary.LittleEndian.PutUint32(buf[i:], colorOnWhite(color.RGBA{s[i], s[i+1], s[i+2], s[i+3]}))
	}
	return buf[:len(s)]
}

// nrgbaRow puts the pixels of s on white into buf.
func nrgbaRow(buf, s []byte) []byte {
	const alphas = 0xff000000ff000000
	d := buf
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
	return buf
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

// ycbcrRows gives the rows of src, with the integer math of color.YCbCrToRGB. It
// gives nil for a layout that it does not know.
func ycbcrRows(src *image.YCbCr) func(buf []byte, y int) []byte {
	b := src.Rect
	w, cw := b.Dx(), b.Dx()
	switch src.SubsampleRatio {
	case image.YCbCrSubsampleRatio444:
	case image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio420:
		if b.Min.X < 0 || b.Min.X%2 != 0 {
			return nil
		}
		cw = (w + 1) / 2
	default:
		return nil
	}
	return func(buf []byte, y int) []byte {
		yi, ci := src.YOffset(b.Min.X, b.Min.Y+y), src.COffset(b.Min.X, b.Min.Y+y)
		ycbcrRow(buf[:4*w], src.Y[yi:][:w], src.Cb[ci:][:cw], src.Cr[ci:][:cw])
		return buf[:4*w]
	}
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

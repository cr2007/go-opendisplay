package imaging

import (
	"bytes"
	"image"
	"image/color"
	"math/rand/v2"
	"testing"
)

// overWhite is one channel of Pillow Image.alpha_composite on opaque white.
func overWhite(s, a uint8) uint8 {
	if a == 0 {
		return 255
	}
	const prec = 7
	sa := uint32(a)
	blend := 255 * (255 - sa)
	outa255 := sa*255 + blend
	coef1 := sa * 255 * 255 * (1 << prec) / outa255
	coef2 := 255*(1<<prec) - coef1
	tmp := uint32(s)*coef1 + 255*coef2 + (0x80 << prec)
	return uint8((((tmp >> 8) + tmp) >> 8) >> prec)
}

// plainNormalize is Normalize with one At call for each pixel.
func plainNormalize(src image.Image) *image.RGBA {
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			c := color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			out.SetRGBA(x, y, color.RGBA{overWhite(c.R, c.A), overWhite(c.G, c.A), overWhite(c.B, c.A), 255})
		}
	}
	return out
}

// noise fills p with random bytes.
func noise(r *rand.Rand, p []byte) []byte {
	for i := range p {
		p[i] = uint8(r.Uint32())
	}
	return p
}

type subImager interface {
	image.Image
	SubImage(image.Rectangle) image.Image
}

// noiseImage gives an image of random pixels. kind 0 to 4 has any alpha, large
// clear and opaque areas, a palette, no alpha and one pixel with alpha. Each
// higher kind is the YCbCr layout of that number less 5.
func noiseImage(kind uint8, size image.Rectangle, r *rand.Rand) subImager {
	switch kind {
	case 0, 1:
		m := image.NewNRGBA(size)
		noise(r, m.Pix)
		for i := 3; i < len(m.Pix); i += 4 {
			area := kind == 1 && r.IntN(20) > 0
			if area {
				m.Pix[i] = uint8(255 * (i / 64 % 2))
			}
		}
		return m
	case 2:
		m, c := image.NewPaletted(size, nil), noise(r, make([]byte, 4*256))
		for ; len(c) > 0; c = c[4:] {
			m.Palette = append(m.Palette, color.NRGBA{c[0], c[1], c[2], c[3]})
		}
		noise(r, m.Pix)
		return m
	case 3, 4:
		m := noiseRGBA(size.Dx(), size.Dy(), r.Uint64())
		m.Pix[3+4*r.IntN(len(m.Pix)/4)] = 255 - uint8(kind-3)
		return m
	}
	m := image.NewYCbCr(size, image.YCbCrSubsampleRatio(kind-5))
	noise(r, m.Y)
	noise(r, m.Cb)
	noise(r, m.Cr)
	return m
}

func FuzzNormalizeAndRotate(f *testing.F) {
	for kind := range uint8(9) {
		f.Add(kind, uint8(77), uint8(13), uint8(0), uint64(kind))
		f.Add(kind, uint8(0), uint8(2), uint8(0), uint64(kind))
		f.Add(kind, uint8(64), uint8(9), uint8(3), uint64(kind))
		f.Add(kind, uint8(98), uint8(3), uint8(9), uint64(kind))
		f.Add(kind, uint8(1), uint8(1), uint8(6), uint64(kind))
	}
	f.Fuzz(func(t *testing.T, kind, wb, hb, at uint8, seed uint64) {
		w, h, x, y := int(wb), int(hb), int(at%5), int(at/5%5)
		src := noiseImage(kind%9, image.Rect(0, 0, x+w+1+int(at%3), y+h+1), rand.New(rand.NewPCG(seed, 1)))
		img := src.SubImage(image.Rect(x, y, x+w, y+h))
		// Step 1: Compare Normalize with the plain form.
		want := plainNormalize(img)
		got := Normalize(img)
		if d := diffRGB(got, want); d != "" || !got.Opaque() {
			t.Fatalf("Normalize(%T %v), not as with At: %s, opaque %v", img, img.Bounds(), d, got.Opaque())
		}
		// Step 2: Look for each pixel in the rotated images.
		r90, _ := Rotate(got, Rotate90)
		r180, _ := Rotate(got, Rotate180)
		r270, _ := Rotate(got, Rotate270)
		for i := range want.Rect.Dx() * want.Rect.Dy() {
			x, y := i%w, i/w
			turned := [3]color.RGBA{r90.RGBAAt(h-1-y, x), r180.RGBAAt(w-1-x, h-1-y), r270.RGBAAt(y, w-1-x)}
			if c := want.RGBAAt(x, y); turned != [3]color.RGBA{c, c, c} {
				t.Fatalf("Rotate of %dx%d: pixel (%d,%d) is %v, and %v after 90, 180 and 270 degrees", w, h, x, y, c, turned)
			}
		}
		// Step 3: Compare the fit that converts the rows on demand with Fit of the plain form.
		r := rand.New(rand.NewPCG(seed, 2))
		for i := range 16 {
			mode, turn := i%4, i/4*90
			fw, fh := 1+r.IntN(120), 1+r.IntN(120)
			fitted, err := fitAny(img, turn, fw, fh, mode)
			if w == 0 || h == 0 {
				if err == nil {
					t.Fatalf("fit mode %d took an image of %dx%d", mode, w, h)
				}
				continue
			}
			turned, _ := Rotate(want, Rotation(turn))
			plain, _ := Fit(turned, fw, fh, FitMode(mode))
			if err != nil || !bytes.Equal(makePicture(r, fitted).Pix, plain.Pix) {
				t.Fatalf("fit mode %d of %T %v, turned by %d, to %dx%d, not as Fit of Rotate of Normalize: %v", mode, img, img.Bounds(), turn, fw, fh, err)
			}
		}
	})
}

// TestNormalizeOfOddImages gives images with no pixels but a stride, and one with
// no palette.
func TestNormalizeOfOddImages(t *testing.T) {
	none, some := image.Rect(0, 0, 0, 2), image.Rect(0, 0, 3, 2)
	for _, src := range []image.Image{
		&image.RGBA{Stride: 12, Rect: none},
		&image.NRGBA{Stride: 12, Rect: none},
		&image.Paletted{Stride: 3, Rect: none},
		&image.YCbCr{YStride: 4, CStride: 4, Rect: none},
		image.NewPaletted(some, nil),
	} {
		got, want := Normalize(src), image.NewRGBA(src.Bounds())
		if got.Rect != want.Rect || !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("Normalize(%T %v) gives %v %v, want %v", src, src.Bounds(), got.Rect, got.Pix, want.Pix)
		}
	}
}

func TestOnWhiteMatchesPillow(t *testing.T) {
	for i := range uint32(1 << 16) {
		a, r, g, b := uint8(i>>8), uint8(i), uint8(i)^0x55, 255-uint8(i)
		got := onWhite(uint32(a)<<24 | uint32(b)<<16 | uint32(g)<<8 | uint32(r))
		want := 255<<24 | uint32(overWhite(b, a))<<16 | uint32(overWhite(g, a))<<8 | uint32(overWhite(r, a))
		if got != want {
			t.Fatalf("alpha %d, channels %d, %d, %d: got %08x, want %08x", a, r, g, b, got, want)
		}
	}
}

func TestYCbCrRowAllColors(t *testing.T) {
	y, cb, cr := make([]byte, 256), make([]byte, 256), make([]byte, 256)
	want, got := make([]byte, 4*256), make([]byte, 4*256+1)
	for i := range y {
		y[i] = uint8(i)
	}
	step := 1
	if testing.Short() {
		step = 7
	}
	for c := 0; c < 1<<16; c += step {
		for i := range y {
			cb[i], cr[i] = uint8(c>>8), uint8(c)
			r, g, b := color.YCbCrToRGB(y[i], cb[i], cr[i])
			want[4*i], want[4*i+1], want[4*i+2], want[4*i+3] = r, g, b, 255
		}
		for name, row := range map[string]func(dst, y, cb, cr []byte){"ycbcrRow": ycbcrRow, "ycbcrPixels": ycbcrPixels} {
			for half := range 2 {
				clear(got)
				row(got, y, cb[:256>>half], cr[:256>>half])
				if !bytes.Equal(got[:len(want)], want) || got[len(want)] != 0 {
					t.Fatalf("%s, Cb %d, Cr %d, half %d: not as color.YCbCrToRGB", name, c>>8, c&255, half)
				}
			}
		}
	}
}

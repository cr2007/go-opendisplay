// Package imaging prepares source images for OpenDisplay panels and encodes
// palette images to the firmware wire formats. It is a port of the image
// steps of py-opendisplay, except dithering. Resampling matches Pillow 13.0.0
// byte for byte.
package imaging

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"

	"github.com/cr2007/go-opendisplay/internal/par"
)

// Rotation is a clockwise source rotation in degrees.
type Rotation int

// Rotation values, as in py-opendisplay models.enums.Rotation.
const (
	Rotate0   Rotation = 0
	Rotate90  Rotation = 90
	Rotate180 Rotation = 180
	Rotate270 Rotation = 270
)

// FitMode selects how a source image maps to the panel size.
type FitMode int

// FitMode values, as in py-opendisplay models.enums.FitMode.
const (
	FitStretch FitMode = 0 // distort to the exact size
	FitContain FitMode = 1 // scale to fit inside, pad with white
	FitCover   FitMode = 2 // scale to cover, crop the overflow
	FitCrop    FitMode = 3 // no scaling, center crop, pad with white
)

// Normalize returns src as an opaque RGBA image at the origin: src itself when
// it is one, else a copy with transparency on white, as Pillow alpha_composite
// does. It does not apply an embedded ICC profile; package icc does that.
func Normalize(src image.Image) *image.RGBA {
	r, ok := src.(*image.RGBA)
	alreadyNormal := ok && r.Rect.Min == (image.Point{}) && r.Opaque()
	if alreadyNormal {
		return r
	}
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	if o, ok := src.(interface{ Opaque() bool }); ok && o.Opaque() {
		draw.Draw(out, out.Rect, src, b.Min, draw.Src)
		return out
	}
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			c := color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] =
				overWhite(c.R, c.A), overWhite(c.G, c.A), overWhite(c.B, c.A), 255
		}
	}
	return out
}

// overWhite gives the channel value s at alpha a on white, with the integer
// math of Pillow Image.alpha_composite.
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

// Rotate rotates img clockwise, as py-opendisplay _rotate_source_image does.
func Rotate(img *image.RGBA, r Rotation) (*image.RGBA, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	var out *image.RGBA
	var at func(x, y int) (int, int)
	switch r {
	case Rotate0:
		return img, nil
	case Rotate90:
		out = image.NewRGBA(image.Rect(0, 0, h, w))
		at = func(x, y int) (int, int) { return y, h - 1 - x }
	case Rotate180:
		out = image.NewRGBA(image.Rect(0, 0, w, h))
		at = func(x, y int) (int, int) { return w - 1 - x, h - 1 - y }
	case Rotate270:
		out = image.NewRGBA(image.Rect(0, 0, h, w))
		at = func(x, y int) (int, int) { return w - 1 - y, x }
	default:
		return nil, fmt.Errorf("imaging: unknown rotation %d", r)
	}
	ow, oh := out.Rect.Dx(), out.Rect.Dy()
	for y := range oh {
		for x := range ow {
			sx, sy := at(x, y)
			s := img.PixOffset(img.Rect.Min.X+sx, img.Rect.Min.Y+sy)
			copy(out.Pix[out.PixOffset(x, y):][:4], img.Pix[s:s+4])
		}
	}
	return out, nil
}

// MaxSide is the longest source side, in pixels, that Fit takes. The resize
// table grows with each pixel of a side (ADR 9 item 22).
const MaxSide = 65535

// Fit fits img to w x h, as py-opendisplay fit_image does.
func Fit(img *image.RGBA, w, h int, mode FitMode) (*image.RGBA, error) {
	if w < 1 || h < 1 {
		return nil, fmt.Errorf("imaging: bad target size %dx%d", w, h)
	}
	sw, sh := img.Rect.Dx(), img.Rect.Dy()
	if sw < 1 || sh < 1 {
		return nil, fmt.Errorf("imaging: empty source image %dx%d", sw, sh)
	}
	if sw > MaxSide || sh > MaxSide {
		return nil, fmt.Errorf("imaging: source image %dx%d has a side above the %d px limit", sw, sh, MaxSide)
	}
	switch mode {
	case FitStretch:
		return resize(img, w, h, [4]float32{0, 0, float32(sw), float32(sh)}), nil
	case FitContain:
		return pad(img, w, h), nil
	case FitCover:
		return cover(img, w, h), nil
	case FitCrop:
		cw, ch := min(sw, w), min(sh, h)
		out := whiteCanvas(w, h)
		sub := img.SubImage(image.Rect(0, 0, cw, ch).Add(img.Rect.Min).Add(image.Pt((sw-cw)/2, (sh-ch)/2)))
		draw.Draw(out, image.Rect(0, 0, cw, ch).Add(image.Pt((w-cw)/2, (h-ch)/2)), sub, sub.Bounds().Min, draw.Src)
		return out, nil
	}
	return nil, fmt.Errorf("imaging: unknown fit mode %d", mode)
}

func whiteCanvas(w, h int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range out.Pix {
		out.Pix[i] = 255
	}
	return out
}

// pad scales img to fit inside w x h with its aspect ratio kept, and centres it
// on a white image of w x h.
func pad(img *image.RGBA, w, h int) *image.RGBA {
	sw, sh := img.Rect.Dx(), img.Rect.Dy()
	rw, rh := w, h
	imRatio, destRatio := float64(sw)/float64(sh), float64(w)/float64(h)
	if imRatio != destRatio {
		if imRatio > destRatio {
			rh = int(math.RoundToEven(float64(sh) / float64(sw) * float64(w)))
		} else {
			rw = int(math.RoundToEven(float64(sw) / float64(sh) * float64(h)))
		}
	}
	out := whiteCanvas(w, h)
	if rw == 0 || rh == 0 {
		return out
	}
	resized := resize(img, rw, rh, [4]float32{0, 0, float32(sw), float32(sh)})
	var off image.Point
	if rw != w {
		off.X = int(math.RoundToEven(float64(w-rw) * 0.5))
	} else {
		off.Y = int(math.RoundToEven(float64(h-rh) * 0.5))
	}
	draw.Draw(out, image.Rect(0, 0, rw, rh).Add(off), resized, resized.Rect.Min, draw.Src)
	return out
}

// cover scales the centre part of img that has the aspect ratio of w x h to
// w x h.
func cover(img *image.RGBA, w, h int) *image.RGBA {
	lw, lh := float64(img.Rect.Dx()), float64(img.Rect.Dy())
	liveRatio, outRatio := lw/lh, float64(w)/float64(h)
	cw, ch := lw, lh
	if liveRatio != outRatio {
		if liveRatio >= outRatio {
			cw = outRatio * lh
		} else {
			ch = lw / outRatio
		}
	}
	left, top := float64((lw-cw)*0.5), float64((lh-ch)*0.5)
	return resize(img, w, h, [4]float32{float32(left), float32(top), float32(left + cw), float32(top + ch)})
}

// resize resamples the box of img to w x h with the Lanczos filter of Pillow,
// byte for byte.
func resize(img *image.RGBA, w, h int, box [4]float32) *image.RGBA {
	in := img
	if img.Rect.Min != (image.Point{}) {
		in = image.NewRGBA(image.Rect(0, 0, img.Rect.Dx(), img.Rect.Dy()))
		draw.Draw(in, in.Rect, img, img.Rect.Min, draw.Src)
	}
	inW, inH := in.Rect.Dx(), in.Rect.Dy()
	wholePixelCrop := box[0] == float32(int(box[0])) && box[2]-box[0] == float32(w) &&
		box[1] == float32(int(box[1])) && box[3]-box[1] == float32(h)
	if wholePixelCrop {
		out := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(out, out.Rect, in, image.Pt(int(box[0]), int(box[1])), draw.Src)
		return out
	}

	needH := w != inW || box[0] != 0 || box[2] != float32(w)
	needV := h != inH || box[1] != 0 || box[3] != float32(h)
	hFirst := !(inH-h > 0 && inH-h > (inW-w)*2)

	var bv, bh []int
	var kv, kh []int32
	var ksv, ksh int
	needsVerticalCoeffs := (needH && hFirst) || needV
	if needsVerticalCoeffs {
		ksv, bv, kv = coeffs(inH, box[1], box[3], h)
	}
	yFirst, yLast := 0, inH
	if needH {
		if hFirst {
			yFirst = bv[0]
			yLast = bv[h*2-2] + bv[h*2-1]
			for i := range h {
				bv[i*2] -= yFirst
			}
		}
		ksh, bh, kh = coeffs(inW, box[0], box[2], w)
	}
	// Step 1: Run the passes in the order of Pillow.
	cur := in
	if hFirst {
		cur = passesHFirst(cur, w, h, yFirst, yLast, needH, needV, filter{ksh, bh, kh}, filter{ksv, bv, kv})
	} else {
		if needV {
			cur = passV(cur, cur.Rect.Dx(), h, ksv, bv, kv)
		}
		if needH {
			cur = passH(cur, w, h, 0, ksh, bh, kh)
		}
	}
	return cur
}

const precBits = 32 - 8 - 2

// lanczos gives the Lanczos kernel with 3 lobes at x. It is 0 outside [-3, 3).
func lanczos(x float64) float64 {
	if -3.0 <= x && x < 3.0 {
		return sinc(x) * sinc(x/3)
	}
	return 0
}

// sinc gives sin(pi x)/(pi x), and 1 at x = 0.
func sinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	x = x * math.Pi
	return math.Sin(x) / x
}

// coeffs gives the kernel size, the first input pixel and the pixel count of
// each output pixel, and the fixed-point weights, for a resample of the input
// span in0..in1 to outSize pixels.
func coeffs(inSize int, in0, in1 float32, outSize int) (int, []int, []int32) {
	// Step 1: compute the filter width.
	scale := float64(in1-in0) / float64(outSize)
	filterscale := max(scale, 1.0)
	support := float64(3.0 * filterscale)
	ksize := int(math.Ceil(support))*2 + 1
	bounds := make([]int, outSize*2)
	kk := make([]int32, outSize*ksize)
	k := make([]float64, ksize)
	inv := 1.0 / filterscale
	// Step 2: make the weights of each output pixel.
	for xx := range outSize {
		center := float64(in0) + float64((float64(xx)+0.5)*scale)
		ww := 0.0
		xmin := max(int(center-support+0.5), 0)
		xmax := min(int(center+support+0.5), inSize) - xmin
		for x := range xmax {
			wt := lanczos(float64(float64(x+xmin)-center+0.5) * inv)
			k[x] = wt
			ww += wt
		}
		// Step 2.1: normalise to fixed point.
		for x := range xmax {
			if ww != 0 {
				k[x] /= ww
			}
			v := float64(k[x] * (1 << precBits))
			if k[x] < 0 {
				kk[xx*ksize+x] = int32(-0.5 + v)
			} else {
				kk[xx*ksize+x] = int32(0.5 + v)
			}
		}
		bounds[xx*2], bounds[xx*2+1] = xmin, xmax
	}
	return ksize, bounds, kk
}

// clip8 gives the fixed-point sum ss as a byte, clamped to 0..255.
func clip8(ss int32) uint8 {
	v := ss >> precBits
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// hRow filters the RGBA row line into w pixels of dst, with alpha 255.
func hRow(dst, line []byte, w, ksize int, bounds []int, kk []int32) {
	dst = dst[:4*w]
	for xx := range w {
		xmin, xmax := bounds[xx*2], bounds[xx*2+1]
		k := kk[xx*ksize:][:xmax]
		src := line[xmin*4:][:4*xmax]
		s0, s1, s2 := int32(1<<(precBits-1)), int32(1<<(precBits-1)), int32(1<<(precBits-1))
		for x, kv := range k {
			p := src[4*x : 4*x+3]
			s0 += int32(p[0]) * kv
			s1 += int32(p[1]) * kv
			s2 += int32(p[2]) * kv
		}
		o := dst[4*xx : 4*xx+4]
		o[0], o[1], o[2], o[3] = clip8(s0), clip8(s1), clip8(s2), 255
	}
}

// vRow filters the source rows that row gives into w pixels of dst, with alpha 255.
// acc is scratch space of 3*w values.
func vRow(dst []byte, acc []int32, w int, kk []int32, row func(y int) []byte) {
	for i := range acc {
		acc[i] = 1 << (precBits - 1)
	}
	for y, kv := range kk {
		src := row(y)[:4*w]
		for xx := range w {
			p, a := src[4*xx:4*xx+3], acc[3*xx:3*xx+3]
			a[0] += int32(p[0]) * kv
			a[1] += int32(p[1]) * kv
			a[2] += int32(p[2]) * kv
		}
	}
	dst = dst[:4*w]
	for xx := range w {
		a, o := acc[3*xx:3*xx+3], dst[4*xx:4*xx+4]
		o[0], o[1], o[2], o[3] = clip8(a[0]), clip8(a[1]), clip8(a[2]), 255
	}
}

// passH filters h rows of in to w pixels each, from the source row offset.
func passH(in *image.RGBA, w, h, offset, ksize int, bounds []int, kk []int32) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	par.For(h, func(y0, y1 int) {
		for yy := y0; yy < y1; yy++ {
			hRow(out.Pix[yy*out.Stride:], in.Pix[(yy+offset)*in.Stride:], w, ksize, bounds, kk)
		}
	})
	return out
}

// passV filters the columns of in to h pixels each. The width w does not change.
func passV(in *image.RGBA, w, h, ksize int, bounds []int, kk []int32) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	par.For(h, func(y0, y1 int) {
		acc := make([]int32, 3*w)
		for yy := y0; yy < y1; yy++ {
			ymin, ymax := bounds[yy*2], bounds[yy*2+1]
			vRow(out.Pix[yy*out.Stride:], acc, w, kk[yy*ksize:][:ymax], func(y int) []byte {
				return in.Pix[(y+ymin)*in.Stride:]
			})
		}
	})
	return out
}

type filter struct {
	ksize  int
	bounds []int
	kk     []int32
}

// passesHFirst runs the needed passes, horizontal before vertical.
func passesHFirst(in *image.RGBA, w, h, yFirst, yLast int, needH, needV bool, fh, fv filter) *image.RGBA {
	switch {
	case needH && needV:
		return passHV(in, w, h, yFirst, fh, fv)
	case needH:
		return passH(in, w, yLast-yFirst, yFirst, fh.ksize, fh.bounds, fh.kk)
	}
	return passV(in, w, h, fv.ksize, fv.bounds, fv.kk)
}

// passHV is passH then passV with a ring of ksv filtered rows for each
// worker, so the middle image is never built.
func passHV(in *image.RGBA, w, h, offset int, fh, fv filter) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	par.For(h, func(y0, y1 int) {
		ksv, bv, kv := fv.ksize, fv.bounds, fv.kk
		ring := make([]byte, ksv*4*w)
		tag := make([]int, ksv)
		for i := range tag {
			tag[i] = -1
		}
		acc := make([]int32, 3*w)
		for yy := y0; yy < y1; yy++ {
			ymin, ymax := bv[yy*2], bv[yy*2+1]
			vRow(out.Pix[yy*out.Stride:], acc, w, kv[yy*ksv:][:ymax], func(y int) []byte {
				r := y + ymin
				slot := r % ksv
				row := ring[slot*4*w:][:4*w]
				if tag[slot] != r {
					hRow(row, in.Pix[(r+offset)*in.Stride:], w, fh.ksize, fh.bounds, fh.kk)
					tag[slot] = r
				}
				return row
			})
		}
	})
	return out
}

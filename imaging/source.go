// Package imaging prepares source images for OpenDisplay panels and encodes
// palette images to the firmware wire formats. It is a port of the image
// steps of py-opendisplay, except dithering. Resampling matches Pillow 13.0.0
// byte for byte.
package imaging

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"math"
	"slices"

	"github.com/cr2007/go-opendisplay/internal/onepass"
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
	alreadyNormal := ok && r.Rect.Min == (image.Point{}) && opaque(r)
	if alreadyNormal {
		return r
	}
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	if b.Empty() {
		return out
	}
	// Step 1: Convert the common image types directly.
	if p, ok := pictureOf(src); ok {
		for y := range p.h {
			line := out.Pix[y*out.Stride:][:out.Stride]
			copy(line, p.row(line, y))
		}
		return out
	}
	if s, ok := src.(*image.Paletted); ok && len(s.Palette) > 0 {
		fromPaletted(out, s)
		return out
	}
	// Step 2: Convert each other type with its own methods.
	if o, ok := src.(interface{ Opaque() bool }); ok && o.Opaque() {
		draw.Draw(out, out.Rect, src, b.Min, draw.Src)
		return out
	}
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			binary.LittleEndian.PutUint32(out.Pix[out.PixOffset(x, y):], colorOnWhite(src.At(b.Min.X+x, b.Min.Y+y)))
		}
	}
	return out
}

// Rotate rotates img clockwise, as py-opendisplay _rotate_source_image does.
func Rotate(img *image.RGBA, r Rotation) (*image.RGBA, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	size := image.Rect(0, 0, h, w)
	// Step 1: Find the first source byte, and the step to the next one in x and in y.
	var first, dx, dy int
	switch r {
	case Rotate0:
		return img, nil
	case Rotate90:
		first, dx, dy = (h-1)*img.Stride, -img.Stride, 4
	case Rotate180:
		size = image.Rect(0, 0, w, h)
		first, dx, dy = (h-1)*img.Stride+4*(w-1), -4, -img.Stride
	case Rotate270:
		first, dx, dy = 4*(w-1), img.Stride, -4
	default:
		return nil, fmt.Errorf("imaging: unknown rotation %d", r)
	}
	// Step 2: Read the last byte here, so the caller gets the panic of an image that is not whole.
	out := image.NewRGBA(size)
	if !size.Empty() {
		_ = img.Pix[(h-1)*img.Stride+4*w-1]
	}
	// Step 3: Copy the pixels in strips of 8 rows.
	const strip = 8
	spread(out, pixels(img), (size.Max.Y+strip-1)/strip, func(lo, hi int) {
		for y0 := lo * strip; y0 < min(hi*strip, size.Max.Y); y0 += strip {
			for x := range size.Max.X {
				from, to := first+x*dx+y0*dy, y0*out.Stride+4*x
				for range min(strip, size.Max.Y-y0) {
					binary.LittleEndian.PutUint32(out.Pix[to:], binary.LittleEndian.Uint32(img.Pix[from:]))
					from, to = from+dy, to+out.Stride
				}
			}
		}
	})
	return out, nil
}

// MaxSide is the longest source side, in pixels, that Fit takes. The resize
// table grows with each pixel of a side (ADR 9 item 22).
const MaxSide = 65535

// Fit fits img to w x h, as py-opendisplay fit_image does.
func Fit(img *image.RGBA, w, h int, mode FitMode) (*image.RGBA, error) {
	p := pixels(img)
	out, err := p.fit(w, h, mode)
	if err != nil {
		return nil, err
	}
	return finish(out), nil
}

func init() { onepass.Fit = fitAny }

// fitAny is Fit of Rotate of Normalize of img. It converts the rows of a common image
// type only when the filter needs them, and it turns the small image, not img.
func fitAny(img image.Image, turn, w, h, mode int) (*onepass.Picture, error) {
	p, ok := pictureOf(img)
	if !ok {
		p = pixels(Normalize(img))
	}
	p.turn = Rotation(turn)
	return p.fit(w, h, FitMode(mode))
}

type rowMaker = func() func(out *image.RGBA, y0, y1 int)

// later gives the picture of w x h pixels that rows makes from in.
func later(w, h int, in picture, rows rowMaker) *onepass.Picture {
	size := image.Rect(0, 0, w, h)
	return &onepass.Picture{RGBA: &image.RGBA{Stride: 4 * w, Rect: size}, Threads: threads(size, in), Rows: rows}
}

// threads gives how many threads make an image of this size from in.
func threads(size image.Rectangle, in picture) int {
	return par.Threads(int64(in.w)*int64(in.h) + int64(size.Dx())*int64(size.Dy()))
}

// finish gives the whole image of p.
func finish(p *onepass.Picture) *image.RGBA {
	if p.Rows == nil {
		return p.RGBA
	}
	out := image.NewRGBA(p.Rect)
	share(p.Rect.Dy(), p.Threads, func(y0, y1 int) {
		p.Rows()(out.SubImage(image.Rect(0, y0, p.Rect.Dx(), y1)).(*image.RGBA), y0, y1)
	})
	return out
}

// fit is Fit for a picture, after its turn.
func (p picture) fit(w, h int, mode FitMode) (*onepass.Picture, error) {
	if w < 1 || h < 1 {
		return nil, fmt.Errorf("imaging: bad target size %dx%d", w, h)
	}
	sw, sh := p.size()
	if sw < 1 || sh < 1 {
		return nil, fmt.Errorf("imaging: empty source image %dx%d", sw, sh)
	}
	if sw > MaxSide || sh > MaxSide {
		return nil, fmt.Errorf("imaging: source image %dx%d has a side above the %d px limit", sw, sh, MaxSide)
	}
	// Step 1: Read the last row here, so the caller gets the panic of an image that is not whole.
	p.row(p.buffer(), p.h-1)
	switch mode {
	case FitStretch:
		return resize(p, w, h, [4]float32{0, 0, float32(sw), float32(sh)}), nil
	case FitContain:
		return pad(p, w, h), nil
	case FitCover:
		return cover(p, w, h), nil
	case FitCrop:
		cw, ch := min(sw, w), min(sh, h)
		out := whiteCanvas(w, h)
		at := image.Rect(0, 0, cw, ch).Add(image.Pt((w-cw)/2, (h-ch)/2))
		p.copyTo(out.SubImage(at).(*image.RGBA), (sw-cw)/2, (sh-ch)/2)
		return &onepass.Picture{RGBA: out}, nil
	}
	return nil, fmt.Errorf("imaging: unknown fit mode %d", mode)
}

func whiteCanvas(w, h int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	white(out)
	return out
}

// white makes all pixels of out white.
func white(out *image.RGBA) {
	first := out.Pix[:4*out.Rect.Dx()]
	for n := copy(first, "\xff"); n < len(first); {
		n += copy(first[n:], first[:n])
	}
	for y := range out.Rect.Dy() {
		copy(out.Pix[y*out.Stride:], first)
	}
}

// pad scales in to fit inside w x h with its aspect ratio kept, and centres it
// on a white image of w x h.
func pad(in picture, w, h int) *onepass.Picture {
	sw, sh := in.size()
	rw, rh := w, h
	imRatio, destRatio := float64(sw)/float64(sh), float64(w)/float64(h)
	if imRatio != destRatio {
		if imRatio > destRatio {
			rh = int(math.RoundToEven(float64(sh) / float64(sw) * float64(w)))
		} else {
			rw = int(math.RoundToEven(float64(sw) / float64(sh) * float64(h)))
		}
	}
	if rw == 0 || rh == 0 {
		return &onepass.Picture{RGBA: whiteCanvas(w, h)}
	}
	var off image.Point
	if rw != w {
		off.X = int(math.RoundToEven(float64(w-rw) * 0.5))
	} else {
		off.Y = int(math.RoundToEven(float64(h-rh) * 0.5))
	}
	// Step 1: Put the scaled rows on white rows.
	small := resize(in, rw, rh, [4]float32{0, 0, float32(sw), float32(sh)})
	if small.Rows == nil {
		out := whiteCanvas(w, h)
		draw.Draw(out, small.Rect.Add(off), small.RGBA, image.Point{}, draw.Src)
		return &onepass.Picture{RGBA: out}
	}
	return later(w, h, in, func() func(out *image.RGBA, y0, y1 int) {
		f := small.Rows()
		return func(out *image.RGBA, y0, y1 int) {
			white(out)
			from, to := max(y0, off.Y), min(y1, off.Y+rh)
			if from < to {
				at := image.Rect(off.X, from-y0, off.X+rw, to-y0).Add(out.Rect.Min)
				f(out.SubImage(at).(*image.RGBA), from-off.Y, to-off.Y)
			}
		}
	})
}

// cover scales the centre part of in that has the aspect ratio of w x h to w x h.
func cover(in picture, w, h int) *onepass.Picture {
	sw, sh := in.size()
	lw, lh := float64(sw), float64(sh)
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
	return resize(in, w, h, [4]float32{float32(left), float32(top), float32(left + cw), float32(top + ch)})
}

// resize resamples the box of in, after its turn, to w x h with the Lanczos filter of
// Pillow, byte for byte.
func resize(in picture, w, h int, box [4]float32) *onepass.Picture {
	wholePixelCrop := box[0] == float32(int(box[0])) && box[2]-box[0] == float32(w) &&
		box[1] == float32(int(box[1])) && box[3]-box[1] == float32(h)
	if wholePixelCrop {
		out := image.NewRGBA(image.Rect(0, 0, w, h))
		in.copyTo(out, int(box[0]), int(box[1]))
		return &onepass.Picture{RGBA: out}
	}
	// Step 1: Make the filters that are needed, and find the order of Pillow.
	sw, sh := in.size()
	fh, fv := filterFor(sw, box[0], box[2], w), filterFor(sh, box[1], box[3], h)
	hFirst := !(sh-h > 0 && sh-h > (sw-w)*2)
	// Step 2: Filter in before its turn: a turn swaps the filters or reverses their order.
	switch in.turn {
	case Rotate0:
		return in.passes(w, h, fh, fv, hFirst)
	case Rotate90:
		fh, fv, hFirst, w, h = fv, fh.reversed(sw), !hFirst, h, w
	case Rotate180:
		fh, fv = fh.reversed(sw), fv.reversed(sh)
	case Rotate270:
		fh, fv, hFirst, w, h = fv.reversed(sh), fh, !hFirst, h, w
	}
	out, _ := Rotate(finish(in.passes(w, h, fh, fv, hFirst)), in.turn)
	return &onepass.Picture{RGBA: out}
}

// filterFor gives the filter of the span in0..in1 of inSize pixels to outSize pixels.
// It is empty when the pixels stay as they are.
func filterFor(inSize int, in0, in1 float32, outSize int) (f filter) {
	samePixels := outSize == inSize && in0 == 0 && in1 == float32(outSize)
	if !samePixels {
		f.ksize, f.bounds, f.kk = coeffs(inSize, in0, in1, outSize)
	}
	return f
}

// reversed gives f for a line of n input pixels in the opposite order, for the output
// pixels in the opposite order.
func (f filter) reversed(n int) filter {
	r := filter{f.ksize, slices.Clone(f.bounds), slices.Clone(f.kk)}
	slices.Reverse(r.kk)
	for i, last := 0, len(f.bounds)-2; i <= last; i += 2 {
		first, count := f.bounds[last-i], f.bounds[last-i+1]
		r.bounds[i], r.bounds[i+1] = n-first-count, count
		// Step 1: The unused weights are now before the used ones.
		k := r.kk[i/2*f.ksize:][:f.ksize]
		clear(k[copy(k, k[f.ksize-count:]):])
	}
	return r
}

// passes runs the filters that are not empty, to w x h pixels.
func (p picture) passes(w, h int, fh, fv filter, hFirst bool) *onepass.Picture {
	if fv.ksize == 0 {
		return passH(p, w, h, 0, fh)
	}
	if fh.ksize == 0 {
		return passV(p, h, fv)
	}
	if hFirst {
		first := fv.bounds[0]
		for i := range h {
			fv.bounds[2*i] -= first
		}
		return passHV(p, w, h, first, fh, fv)
	}
	return passH(pixels(finish(passV(p, h, fv))), w, h, 0, fh)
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
	places := make([][2]float64, outSize)
	period := 1
	for period < outSize && float64(period)*scale != math.Trunc(float64(period)*scale) {
		period++
	}
	for xx := range outSize {
		center := float64(in0) + float64((float64(xx)+0.5)*scale)
		xmin := max(int(center-support+0.5), 0)
		xmax := min(int(center+support+0.5), inSize) - xmin
		bounds[xx*2], bounds[xx*2+1] = xmin, xmax
		// Step 2: copy the weights of an output pixel at the same exact place between its taps.
		places[xx] = [2]float64{float64(xmin) - center, float64(xmax)}
		fine := float64(center * 1024)
		samePlace := xx >= period && places[xx] == places[xx-period] && fine == math.Trunc(fine)
		if samePlace {
			copy(kk[xx*ksize:][:xmax], kk[(xx-period)*ksize:])
			continue
		}
		weights(kk[xx*ksize:][:xmax], k, xmin, center, 1.0/filterscale)
	}
	return ksize, bounds, kk
}

// weights puts the weights of the input pixels from xmin on into kk, in fixed point,
// for an output pixel at center. k is scratch space.
func weights(kk []int32, k []float64, xmin int, center, inv float64) {
	ww := 0.0
	for x := range kk {
		k[x] = lanczos(float64(float64(x+xmin)-center+0.5) * inv)
		ww += k[x]
	}
	for x := range kk {
		if ww != 0 {
			k[x] /= ww
		}
		v := float64(k[x] * (1 << precBits))
		if k[x] < 0 {
			kk[x] = int32(-0.5 + v)
		} else {
			kk[x] = int32(0.5 + v)
		}
	}
}

const maxWeights = 127 << 16

const laneInit = (1<<(precBits-1) + 256<<precBits) * (1 + 1<<32)

var clipped = func() (t [1 << (32 - precBits)]uint8) {
	for i := range t {
		t[i] = uint8(min(max(i-256, 0), 255))
	}
	return t
}()

// pairPixels puts the RGBA lines a and b into dst, as a red, a green and a blue
// plane. A word holds the value of a in its low 32 bits, and of b in its high
// 32 bits (ADR 9 item 10d).
func pairPixels(dst []uint64, a, b []byte) {
	const mask = 0xff | 0xff<<32
	n := len(dst) / 3
	r, g, bl := dst[:n], dst[n:][:n], dst[2*n:][:n]
	for x := range r {
		v := uint64(binary.LittleEndian.Uint32(a[4*x:])) | uint64(binary.LittleEndian.Uint32(b[4*x:]))<<32
		r[x], g[x], bl[x] = v&mask, v>>8&mask, v>>16&mask
	}
}

// putPair rounds and clamps the sums r, g and b, which start at laneInit, to one
// RGBA pixel of p and one of q, with alpha 255.
func putPair(p, q []byte, r, g, b uint64) {
	const hi = 32 + precBits
	binary.LittleEndian.PutUint32(p, 255<<24|uint32(clipped[uint32(b)>>precBits])<<16|uint32(clipped[uint32(g)>>precBits])<<8|uint32(clipped[uint32(r)>>precBits]))
	binary.LittleEndian.PutUint32(q, 255<<24|uint32(clipped[b>>hi])<<16|uint32(clipped[g>>hi])<<8|uint32(clipped[r>>hi]))
}

// hRows filters the two rows in src, made by pairPixels, into w pixels of p and of q.
func hRows(p, q []byte, src []uint64, w int, f filter) {
	n := len(src) / 3
	for xx := range w {
		xmin, xmax := f.bounds[xx*2], f.bounds[xx*2+1]
		k := f.kk[xx*f.ksize:][:xmax]
		r, g, b := src[xmin:][:len(k)], src[n+xmin:][:len(k)], src[2*n+xmin:][:len(k)]
		s0, s1, s2 := uint64(laneInit), uint64(laneInit), uint64(laneInit)
		for x, kv := range k {
			s0 += r[x] * uint64(kv)
			s1 += g[x] * uint64(kv)
			s2 += b[x] * uint64(kv)
		}
		putPair(p[4*xx:], q[4*xx:], s0, s1, s2)
	}
}

// vRow filters rows, made by pairPixels, into the pixels of p and of q. acc is
// scratch space of the length of a row.
func vRow(p, q []byte, acc []uint64, kk []int32, rows [][]uint64) {
	// Step 1: Add the weighted rows, four at a time.
	for j := range acc {
		acc[j] = laneInit
	}
	for ; len(kk) >= 4 && len(rows) >= 4; kk, rows = kk[4:], rows[4:] {
		k0, k1, k2, k3 := uint64(kk[0]), uint64(kk[1]), uint64(kk[2]), uint64(kk[3])
		r0, r1, r2, r3 := rows[0][:len(acc)], rows[1][:len(acc)], rows[2][:len(acc)], rows[3][:len(acc)]
		for j := range acc {
			acc[j] += r0[j]*k0 + r1[j]*k1 + r2[j]*k2 + r3[j]*k3
		}
	}
	for y, kv := range kk {
		for j, v := range rows[y][:len(acc)] {
			acc[j] += v * uint64(kv)
		}
	}
	// Step 2: Round and clamp the sums.
	n := len(acc) / 3
	r, g, b := acc[:n], acc[n:][:n], acc[2*n:][:n]
	for x := range r {
		putPair(p[4*x:], q[4*x:], r[x], g[x], b[x])
	}
}

// spread runs f on parts of 0 to n, on 4 threads at most. It makes out from in, and
// stays on one thread when both are small.
func spread(out *image.RGBA, in picture, n int, f func(lo, hi int)) {
	share(n, threads(out.Rect, in), f)
}

// share runs f on 0 to n, in the given number of parts at most.
func share(n, parts int, f func(lo, hi int)) {
	parts = max(1, min(n, parts))
	par.For(parts, func(lo, hi int) { f(lo*n/parts, hi*n/parts) })
}

// passH filters h rows of in, from the row offset on, to w pixels.
func passH(in picture, w, h, offset int, f filter) *onepass.Picture {
	if rows := fastPass(in, w, offset, f, filter{}); rows != nil {
		return later(w, h, in, rows)
	}
	return later(w, h, in, func() func(out *image.RGBA, y0, y1 int) {
		pair, buf := make([]uint64, 3*in.w), in.buffer()
		return func(out *image.RGBA, y0, y1 int) {
			for y := y0; y < y1; y += 2 {
				next := min(y+1, y1-1)
				p, q := in.pair(buf, y+offset, next+offset)
				pairPixels(pair, p, q)
				hRows(out.Pix[(y-y0)*out.Stride:], out.Pix[(next-y0)*out.Stride:], pair, w, f)
			}
		}
	})
}

type filter struct {
	ksize  int
	bounds []int
	kk     []int32
}

// passHV is passH then a filter of the columns, with a ring of filtered rows for each
// worker, so the middle image is never built.
func passHV(in picture, w, h, offset int, fh, fv filter) *onepass.Picture {
	rows := fastPass(in, w, offset, fh, fv)
	if rows == nil {
		rows = func() func(out *image.RGBA, y0, y1 int) { return ringRows(in, w, offset, fh, fv) }
	}
	return later(w, h, in, rows)
}

const stripW = 256

// passV filters the columns of in to h rows, in strips of stripW columns. So the ring of
// a worker does not grow with the width of in (ADR 9 item 10e). Strips leave no rows to do.
func passV(in picture, h int, f filter) *onepass.Picture {
	w := in.w
	if rows := fastPass(in, w, 0, filter{}, f); rows != nil {
		return later(w, h, in, rows)
	}
	out, src := image.NewRGBA(image.Rect(0, 0, w, h)), in.whole()
	spread(out, in, (w+stripW-1)/stripW, func(s0, s1 int) {
		for x := s0 * stripW; x < min(s1*stripW, w); x += stripW {
			strip := image.Rect(x, 0, min(x+stripW, w), max(h, in.h))
			part := pixels(src.SubImage(strip).(*image.RGBA))
			ringRows(part, part.w, 0, filter{}, f)(out.SubImage(strip).(*image.RGBA), 0, h)
		}
	})
	return &onepass.Picture{RGBA: out}
}

// ringRows gives a function that puts the rows y0 to y1 into out: it filters the rows of
// in with fh to w pixels, keeps them in a ring, and filters the columns with fv. An empty
// fh copies the rows.
func ringRows(in picture, w, offset int, fh, fv filter) func(out *image.RGBA, y0, y1 int) {
	last := in.h - offset - 1
	half := (w + 1) / 2
	right := 4 * (w - half)
	n := fv.ksize + 1
	ring, tag := make([]uint64, n*3*half), make([]int, n)
	for i := range tag {
		tag[i] = -1
	}
	pair, lines, buf := make([]uint64, 3*in.w), make([]byte, 8*w), in.buffer()
	// Step 1: Make a function that filters the rows y and y+1 into the ring.
	fill := func(y int) {
		next := min(y+1, last)
		p, q := in.pair(buf, y+offset, next+offset)
		if fh.ksize > 0 {
			pairPixels(pair, p, q)
			p, q = lines[:4*w], lines[4*w:]
			hRows(p, q, pair, w, fh)
		}
		pairPixels(ring[y%n*3*half:][:3*half], p, p[right:])
		pairPixels(ring[next%n*3*half:][:3*half], q, q[right:])
		tag[y%n], tag[next%n] = y, next
	}
	// Step 2: Filter the columns, with the left and the right half of a row as a pair.
	acc, rows := make([]uint64, 3*half), make([][]uint64, 0, n)
	return func(out *image.RGBA, y0, y1 int) {
		for yy := y0; yy < y1; yy++ {
			ymin, ymax := fv.bounds[yy*2], fv.bounds[yy*2+1]
			rows = rows[:0]
			for y := ymin; y < ymin+ymax; y++ {
				if tag[y%n] != y {
					fill(y)
				}
				rows = append(rows, ring[y%n*3*half:][:3*half])
			}
			line := out.Pix[(yy-y0)*out.Stride:]
			vRow(line, line[right:], acc, fv.kk[yy*fv.ksize:][:ymax], rows)
		}
	}
}

package imaging

import (
	"bytes"
	"image"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"

	"github.com/cr2007/go-opendisplay/internal/onepass"
	"github.com/cr2007/go-opendisplay/internal/par"
)

// clip8 gives the fixed-point sum ss as a byte, clamped to 0..255.
func clip8(ss int32) uint8 {
	return uint8(min(max(ss>>precBits, 0), 255))
}

func oldPassH(in *image.RGBA, w, h, offset, ksize int, bounds []int, kk []int32) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	par.For(h, runtime.GOMAXPROCS(0), func(y0, y1 int) {
		for yy := y0; yy < y1; yy++ {
			line := in.Pix[(yy+offset)*in.Stride:]
			dst := out.Pix[yy*out.Stride:][:4*w]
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
	})
	return out
}

func oldPassV(in *image.RGBA, w, h, ksize int, bounds []int, kk []int32) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	par.For(h, runtime.GOMAXPROCS(0), func(y0, y1 int) {
		acc := make([]int32, 3*w)
		for yy := y0; yy < y1; yy++ {
			ymin, ymax := bounds[yy*2], bounds[yy*2+1]
			for i := range acc {
				acc[i] = 1 << (precBits - 1)
			}
			for y, kv := range kk[yy*ksize:][:ymax] {
				src := in.Pix[(y+ymin)*in.Stride:][:4*w]
				for xx := range w {
					p, a := src[4*xx:4*xx+3], acc[3*xx:3*xx+3]
					a[0] += int32(p[0]) * kv
					a[1] += int32(p[1]) * kv
					a[2] += int32(p[2]) * kv
				}
			}
			dst := out.Pix[yy*out.Stride:][:4*w]
			for xx := range w {
				a, o := acc[3*xx:3*xx+3], dst[4*xx:4*xx+4]
				o[0], o[1], o[2], o[3] = clip8(a[0]), clip8(a[1]), clip8(a[2]), 255
			}
		}
	})
	return out
}

// makeRows puts all rows into out with one thread, in bands in a random order.
func makeRows(r *rand.Rand, out *image.RGBA, rows rowMaker) {
	h := out.Rect.Dy()
	f, size := rows(), 1+r.IntN(h)
	for _, i := range r.Perm((h + size - 1) / size) {
		y0, y1 := i*size, min((i+1)*size, h)
		f(out.SubImage(image.Rect(0, y0, out.Rect.Dx(), y1)).(*image.RGBA), y0, y1)
	}
}

// makePicture gives the whole image of p.
func makePicture(r *rand.Rand, p *onepass.Picture) *image.RGBA {
	if p.Rows == nil {
		return p.RGBA
	}
	out := image.NewRGBA(p.Rect)
	makeRows(r, out, p.Rows)
	return out
}

func TestPassHVMatchesPasses(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 9))
	for range 300 {
		inW, inH := 1+r.IntN(90), 1+r.IntN(90)
		w, h := 1+r.IntN(90), 1+r.IntN(90)
		in := noiseRGBA(inW, inH, uint64(r.IntN(256)))
		x0, y0 := float32(r.IntN(inW)), float32(r.IntN(inH))
		x1, y1 := x0+1+float32(r.IntN(inW-int(x0))), y0+1+float32(r.IntN(inH-int(y0)))
		if r.IntN(2) == 0 {
			x0, y0, x1, y1 = 0, 0, float32(inW), float32(inH)
		}
		ksv, bv, kv := coeffs(inH, y0, y1, h)
		yFirst := bv[0]
		yLast := bv[h*2-2] + bv[h*2-1]
		for i := range h {
			bv[i*2] -= yFirst
		}
		ksh, bh, kh := coeffs(inW, x0, x1, w)
		want := oldPassV(oldPassH(in, w, yLast-yFirst, yFirst, ksh, bh, kh), w, h, ksv, bv, kv)
		got := makePicture(r, passHV(pixels(in), w, h, yFirst, filter{ksh, bh, kh}, filter{ksv, bv, kv}))
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("%dx%d to %dx%d box %v %v %v %v: pixels differ", inW, inH, w, h, x0, y0, x1, y1)
		}
	}
}

// TestOnePassMatchesOldPass checks passH and passV alone, also for one row, one
// column, odd widths and more than one strip.
func TestOnePassMatchesOldPass(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 300 {
		inW, inH, w, h := 1+r.IntN(3*stripW), 1+r.IntN(40), 1+r.IntN(40), 1+r.IntN(40)
		in := noiseRGBA(inW, inH, uint64(r.IntN(256)))
		ks, b, k := coeffs(inW, 0, float32(inW), w)
		got := makePicture(r, passH(pixels(in), w, inH, 0, filter{ks, b, k}))
		if want := oldPassH(in, w, inH, 0, ks, b, k); !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("passH %dx%d to %d columns: pixels differ", inW, inH, w)
		}
		ks, b, k = coeffs(inH, 0, float32(inH), h)
		got = makePicture(r, passV(pixels(in), h, filter{ks, b, k}))
		if want := oldPassV(in, inW, h, ks, b, k); !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("columns of %dx%d to %d rows: pixels differ", inW, inH, h)
		}
	}
}

// TestCoeffsReuseIsExact compares each output pixel with weights made for it alone,
// also for scales that come back to the same place after some pixels.
func TestCoeffsReuseIsExact(t *testing.T) {
	r := rand.New(rand.NewPCG(8, 9))
	for range 500 {
		out := 1 + r.IntN(200)
		in := max(out*(1+r.IntN(20))/4, 1)
		in0 := float32(r.IntN(2*in)) / 4
		in1 := in0 + max((float32(in)-in0)/float32(1+r.IntN(2)), 0.25)
		ks, b, kk := coeffs(in, in0, in1, out)
		scale := float64(in1-in0) / float64(out)
		for xx := range out {
			want := make([]int32, b[xx*2+1])
			weights(want, make([]float64, ks), b[xx*2], float64(in0)+float64((float64(xx)+0.5)*scale), 1/max(scale, 1))
			if got := kk[xx*ks:][:len(want)]; !slices.Equal(got, want) {
				t.Fatalf("%d of [%v,%v] to %d, pixel %d: weights %v, want %v", in, in0, in1, out, xx, got, want)
			}
		}
	}
}

// TestTallSourceNeedsLittleMemory checks that the rings of the workers do not
// grow with the width of the source, and that a YCbCr source is not copied whole.
func TestTallSourceNeedsLittleMemory(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(8))
	for _, c := range []struct {
		in    image.Image
		limit uint64
	}{
		{noiseRGBA(600, 4000, 255), 8 << 20},
		{image.NewYCbCr(image.Rect(0, 0, 2000, 1500), image.YCbCrSubsampleRatio420), 3 << 20},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		p, err := fitAny(c.in, 0, 100, 50, int(FitStretch))
		if err != nil {
			t.Fatal(err)
		}
		finish(p)
		runtime.ReadMemStats(&after)
		if grew := after.TotalAlloc - before.TotalAlloc; grew > c.limit {
			t.Errorf("a resize of %T %v to 100x50 needs %d bytes, want %d at most", c.in, c.in.Bounds(), grew, c.limit)
		}
	}
}

// TestLaneSumsStayInRange checks that the worst pixels keep each sum of a lane
// word from 0 to 2^32-1, so that one lane never changes the other. It also checks that
// the weights add up to maxWeights at most, so the sums of fastPass fit an int32.
func TestLaneSumsStayInRange(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for i := range 3000 {
		in, out := 1+r.IntN(300), 1+r.IntN(300)
		if i%300 == 0 {
			in = MaxSide - r.IntN(300)
		}
		in0 := r.Float32() * float32(in-1)
		in1 := in0 + r.Float32()*(float32(in)-in0)
		ks, b, kk := coeffs(in, in0, in1, out)
		for xx := range out {
			lo, hi := int64(uint32(laneInit&0xffffffff)), int64(uint32(laneInit&0xffffffff))
			for _, k := range kk[xx*ks:][:b[xx*2+1]] {
				lo += 255 * int64(min(k, 0))
				hi += 255 * int64(max(k, 0))
			}
			if sum := (hi - lo) / 255; sum > maxWeights {
				t.Fatalf("%d of [%v,%v] to %d, pixel %d: the weights add up to %d", in, in0, in1, out, xx, sum)
			}
			if lo < 0 || hi > math.MaxUint32 {
				t.Fatalf("%d of [%v,%v] to %d, pixel %d: sums from %d to %d", in, in0, in1, out, xx, lo, hi)
			}
		}
	}
}

// TestCoeffsSizeIsLinear pins the accepted cost of a long source side (ADR 9 item 22).
func TestCoeffsSizeIsLinear(t *testing.T) {
	for _, c := range []struct{ in, out int }{{1, 480}, {800, 480}, {100_000, 1}, {4_000_000, 480}} {
		if _, _, kk := coeffs(c.in, 0, float32(c.in), c.out); len(kk) > 6*c.in+7*c.out {
			t.Errorf("coeffs %d to %d: %d weights, want at most %d", c.in, c.out, len(kk), 6*c.in+7*c.out)
		}
	}
}

//go:build !purego

package imaging

import (
	"bytes"
	"image"
	"math/rand/v2"
	"os"
	"runtime"
	"syscall"
	"testing"
)

// guarded gives n bytes, a whole number of pages, between two pages that stop the
// program on a read or a write.
func guarded(t *testing.T, n int) []byte {
	page := os.Getpagesize()
	m, err := syscall.Mmap(-1, 0, n+2*page, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Munmap(m) })
	for _, edge := range [][]byte{m[:page], m[page+n:]} {
		if err := syscall.Mprotect(edge, syscall.PROT_NONE); err != nil {
			t.Fatal(err)
		}
	}
	return m[page:][:n:n]
}

// guardedImage puts an image at the start or at the end of mem, with gap bytes
// between its rows.
func guardedImage(mem []byte, w, h, gap int, atEnd bool) *image.RGBA {
	stride := 4*w + gap
	n := stride*h - gap
	if atEnd {
		mem = mem[len(mem)-n:]
	}
	return &image.RGBA{Pix: mem[:n:n], Stride: stride, Rect: image.Rect(0, 0, w, h)}
}

// randomFilter gives the Lanczos filter of a random crop, or random weights up to
// the limit that TestLaneSumsStayInRange proves for Lanczos.
func randomFilter(r *rand.Rand, in, out int) filter {
	if r.IntN(2) == 0 {
		in0 := r.Float32() * float32(in-1)
		in1 := in0 + max(r.Float32()*(float32(in)-in0), 0.01)
		ks, b, k := coeffs(in, in0, in1, out)
		return filter{ks, b, k}
	}
	ksize := 1 + r.IntN(40)
	f := filter{ksize, make([]int, 2*out), make([]int32, ksize*out)}
	for xx := range out {
		count := 1 + r.IntN(min(ksize, in))
		f.bounds[2*xx], f.bounds[2*xx+1] = r.IntN(in-count+1), count
		left := int32(maxWeights)
		k := f.kk[xx*ksize:][:count]
		for i := range k {
			v := r.Int32N(left + 1)
			if r.IntN(3) == 0 {
				v = min(v&^0xffff|0x7fff+r.Int32N(3), left)
			}
			left -= v
			k[i] = v * (1 - 2*r.Int32N(2))
		}
		r.Shuffle(count, func(i, j int) { k[i], k[j] = k[j], k[i] })
	}
	return f
}

// TestFastPassMatchesPlain compares the AVX2 code with the plain sums for random
// sizes, crops and weights, and sees a read or a write outside the images.
func TestFastPassMatchesPlain(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	src, dst := guarded(t, 4<<20), guarded(t, 1<<20)
	const fill = 0xa5
	done := 0
	for i := range 3000 {
		// Step 1: Make a random image of noise, or of only 0 and 255.
		inW, inH, w, h := 1+r.IntN(70), 1+r.IntN(40), 1+r.IntN(70), 1+r.IntN(40)
		switch i % 300 {
		case 0:
			inW, inH = MaxSide-r.IntN(4), 1+r.IntN(3)
		case 1:
			inW, inH = 8+r.IntN(4), MaxSide-r.IntN(4)
		}
		in := guardedImage(src, inW, inH, 4*r.IntN(3), r.IntN(2) == 0)
		rand.NewChaCha8([32]byte{byte(i), byte(i >> 8)}).Read(in.Pix)
		for j := range in.Pix {
			if i%3 == 0 {
				in.Pix[j] = uint8(int8(in.Pix[j]) >> 7)
			}
		}
		// Step 2: Run the plain passes.
		offset := r.IntN(inH)
		want := in.SubImage(image.Rect(0, offset, inW, inH)).(*image.RGBA)
		var fh, fv filter
		passes := 1 + r.IntN(3)
		if passes&1 != 0 {
			fh = randomFilter(r, inW, w)
			want = oldPassH(want, w, inH-offset, 0, fh.ksize, fh.bounds, fh.kk)
		} else {
			w = inW
		}
		if passes&2 != 0 {
			fv = randomFilter(r, inH-offset, h)
			want = oldPassV(want, w, h, fv.ksize, fv.bounds, fv.kk)
		} else {
			h = inH - offset
		}
		if 4*w*h > len(dst)/2 {
			continue
		}
		// Step 3: Compare the fast pass, and the bytes between the rows.
		gap := 4 * r.IntN(3)
		out := guardedImage(dst, w, h, gap, r.IntN(2) == 0)
		for j := range out.Pix {
			out.Pix[j] = fill
		}
		rows := fastPass(pixels(in), w, offset, fh, fv)
		if rows == nil {
			continue
		}
		makeRows(r, out, rows)
		done++
		for y := range h {
			row := out.Pix[y*out.Stride:]
			if !bytes.Equal(row[:4*w], want.Pix[y*want.Stride:][:4*w]) {
				t.Fatalf("case %d: %dx%d from row %d to %dx%d, %d and %d taps: row %d differs", i, inW, inH, offset, w, h, fh.ksize, fv.ksize, y)
			}
			if y+1 < h && bytes.Count(row[4*w:out.Stride], []byte{fill}) != gap {
				t.Fatalf("case %d: a write after row %d of %dx%d", i, y, w, h)
			}
		}
	}
	// Step 4: Refuse weights that can overflow a sum.
	in := image.NewRGBA(image.Rect(0, 0, 8, 1))
	heavy := filter{1, make([]int, 2), []int32{-maxWeights - 1}}
	if fastPass(pixels(in), 8, 0, filter{}, heavy) != nil {
		t.Error("the fast pass took weights over the limit")
	}
	// Step 5: Stop at a source row that is not whole, on one thread.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	short := image.NewRGBA(image.Rect(0, 0, 16, 4))
	short.Pix = short.Pix[: len(short.Pix)-1 : len(short.Pix)-1]
	for _, size := range []image.Point{{8, 4}, {16, 2}, {8, 2}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Fit to %v read after the source", size)
				}
			}()
			_, _ = Fit(short, size.X, size.Y, FitStretch)
		}()
	}
	if hasAVX2 && done < 1000 {
		t.Errorf("the fast pass took %d of 3000 cases, want 1000 at least", done)
	}
}

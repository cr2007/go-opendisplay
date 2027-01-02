//go:build !purego

package dither

import (
	"bytes"
	"compress/flate"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
)

// TestMonoLimits compares the limits of green with the matcher for all 2^24
// colours. Run it with UPDATE_GOLDEN=1 to write mono.bin.
func TestMonoLimits(t *testing.T) {
	m := newMatcher(paletteLab(mono))
	if os.Getenv("UPDATE_GOLDEN") != "" {
		writeLimits(t, m)
	}
	limits := readLimits()[7:]
	for i, limit := range limits {
		for g := range 256 {
			if white := g+int(limit) >= 255; white != (m.nearest(uint8(i>>8), uint8(g), uint8(i)) == 1) {
				t.Fatalf("red %d, green %d, blue %d: white is %v", i>>8, g, i&255, white)
			}
		}
	}
}

// writeLimits writes the differences between the limits for m, as readLimits
// reads them.
func writeLimits(t *testing.T, m *matcher) {
	limits, diff := make([]byte, 1<<16), make([]byte, 1<<16)
	for i := range limits {
		for g := uint8(0); m.nearest(uint8(i>>8), g, uint8(i)) == 0; g++ {
			limits[i]++
		}
		limits[i] = 255 - limits[i]
		switch {
		case i%256 != 0:
			diff[i] = limits[i] - limits[i-1]
		case i > 0:
			diff[i] = limits[i] - limits[i-256]
		default:
			diff[i] = limits[i]
		}
	}
	var file bytes.Buffer
	w, err := flate.NewWriter(&file, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(diff); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("mono.bin", file.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	monoFile = file.Bytes()
}

// FuzzLanesMatchPlain compares the bits of the errors and the entries of lanes
// with addTaps and row, also when some rows go to the plain code.
func FuzzLanesMatchPlain(f *testing.F) {
	for seed := range uint8(30) {
		f.Add(uint64(seed), seed*29, seed, seed%4 == 0)
	}
	f.Add(uint64(17), uint8(237), uint8(5), false)
	f.Add(uint64(201), uint8(168), uint8(6), false)
	f.Add(uint64(736), uint8(168), uint8(6), false)
	f.Fuzz(func(t *testing.T, seed uint64, w8, kind uint8, turns bool) {
		if !useLanes {
			t.Skip("the CPU has no AVX2 or FMA")
		}
		const h = 24
		w := laneWidth + laneCount*int(w8)
		r := rand.New(rand.NewPCG(seed, uint64(w)))
		pix, snap := drawKind(r, int(kind), w, h)
		l := newLanes(w, mono, kernels[Burkes], true)
		d, taps := newDiffuser(mono, kernels[Burkes])
		stride := 3 * (w + 4)
		want, got, line := make([]float64, 3*stride), make([]float64, 3*stride), make([]float64, stride)
		sums, out, fast := make([]float64, stride+1), make([]uint8, w), make([]uint8, w)
		step := func(out []uint8, errs []float64, y int) {
			addTaps(sums[6:][:3*w], pix[3*y*w:][:3*w], errs, y, stride, taps, true)
			d.row(out, sums, errs[y%3*stride:][:stride], snap[y*w:][:w], y%2 == 1)
		}
		for y := range h {
			step(out, want, y)
			if turns && r.IntN(4) == 0 {
				l.wait = 1
			}
			clear(fast)
			if l.row(fast, pix[3*y*w:][:3*w], snap[y*w:][:w], got, y) {
				l.move(line, l.errs[y&1], true)
			} else {
				step(fast, got, y)
				copy(line, got[y%3*stride:])
			}
			if !slices.Equal(fast, out) {
				t.Fatalf("width %d, kind %d, row %d: the entries differ", w, kind%7, y)
			}
			if !sameBits(line, want[y%3*stride:][:stride]) {
				t.Fatalf("width %d, kind %d, row %d: the errors differ", w, kind%7, y)
			}
		}
	})
}

// TestLanesLeaveRows counts the rows that the lanes match. For a grey where
// guesses do not agree they must try few rows, because each one costs more.
// Small errors from a dot in a blue picture must not stop them.
func TestLanesLeaveRows(t *testing.T) {
	if !useLanes {
		t.Skip("the CPU has no AVX2 or FMA")
	}
	const w, h = 800, 480
	for _, c := range []struct {
		pixel    string
		dot      uint8
		low, top int
	}{{"UUU", 'U', 1, 10}, {"\xaa\xaa\xaa", 170, 1, 10}, {"ddd", 'd', 440, 480}, {"\xf0\xf0\xf0", 240, 440, 480}, {"\x00\x00d", 9, 300, 480}} {
		pix := bytes.Repeat([]byte(c.pixel), w*h)
		pix[0] = c.dot
		l := newLanes(w, mono, kernels[Burkes], true)
		d, taps := newDiffuser(mono, kernels[Burkes])
		stride := 3 * (w + 4)
		errs, sums, out, snap := make([]float64, 3*stride), make([]float64, stride+1), make([]uint8, w), make([]uint16, w)
		rows := 0
		for y := range h {
			if l.row(out, pix[3*y*w:][:3*w], snap, errs, y) {
				rows++
				continue
			}
			addTaps(sums[6:][:3*w], pix[3*y*w:][:3*w], errs, y, stride, taps, true)
			d.row(out, sums, errs[y%3*stride:][:stride], snap, y%2 == 1)
		}
		if rows < c.low || rows > c.top {
			t.Errorf("pixels %x: the lanes match %d of %d rows, want %d to %d", c.pixel, rows, h, c.low, c.top)
		}
	}
}

// TestLanesRefuseTinyErrors checks that the lanes do not read an error whose
// products can be inexact from the plain code.
func TestLanesRefuseTinyErrors(t *testing.T) {
	if !useLanes {
		t.Skip("the CPU has no AVX2 or FMA")
	}
	const w = laneWidth
	for _, c := range []struct {
		err  float64
		want bool
	}{{0, true}, {0x1p-960, true}, {0x1p-963, false}, {-0x1p-1060, false}} {
		l, ring := newLanes(w, mono, kernels[Burkes], true), make([]float64, 9*(w+4))
		l.plain, ring[3*(w/2)] = true, c.err
		if got := l.row(make([]uint8, w), bytes.Repeat([]byte{9}, 3*w), make([]uint16, w), ring, 1); got != c.want {
			t.Errorf("error %g: the lanes match the row: %v, want %v", c.err, got, c.want)
		}
	}
}

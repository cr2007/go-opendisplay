package icc

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// The goldens come from LittleCMS through Pillow ImageCms. See
// testdata/README.md and tools/oracle/gen_icc.py.

func readRGBA(t *testing.T, name string) *image.RGBA {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Rect, img, img.Bounds().Min, draw.Src)
	return out
}

// TestProfileFiles checks that testdata/*.icc holds the profiles that the
// specs build, so that the oracle and the Go code read the same bytes.
// WRITE_ICC=1 writes the files.
func TestProfileFiles(t *testing.T) {
	for _, s := range specs {
		file := filepath.Join("testdata", s.name+".icc")
		want := s.build()
		if os.Getenv("WRITE_ICC") == "1" {
			if err := os.WriteFile(file, want, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s differs from the built profile (err %v). Run WRITE_ICC=1 go test ./icc -run TestProfileFiles, then tools/oracle/gen_icc.py", file, err)
		}
	}
}

type diffStats struct {
	maxDiff, differing, pixels int
	maxDE                      float64
}

func compare(got, want *image.RGBA) diffStats {
	st := diffStats{pixels: len(got.Pix) / 4}
	for i := 0; i < len(got.Pix); i += 4 {
		d := 0
		for c := range 3 {
			d = max(d, abs(int(got.Pix[i+c])-int(want.Pix[i+c])))
		}
		if d == 0 {
			continue
		}
		st.differing++
		st.maxDiff = max(st.maxDiff, d)
		st.maxDE = max(st.maxDE, deltaE2000(lab(got.Pix[i:i+3]), lab(want.Pix[i:i+3])))
	}
	return st
}

func abs(x int) int { return max(x, -x) }

func TestParityWithLittleCMS(t *testing.T) {
	lattice := readRGBA(t, "lattice.png")
	for _, s := range specs {
		p := mustParse(t, s.build())
		got := &image.RGBA{Pix: append([]uint8(nil), lattice.Pix...), Stride: lattice.Stride, Rect: lattice.Rect}
		p.ToSRGB(got)
		// Pillow default flags: lcms rounds in 8-bit fixed point, which differs from float
		// math by one code value. NOOPTIMIZE: lcms keeps its float pipeline, the same
		// math as this package.
		for _, ref := range []struct {
			name   string
			maxPct float64 // most pixels allowed to differ, in percent
		}{{"default", 100}, {"noopt", 0.1}} {
			st := compare(got, readRGBA(t, s.name+"."+ref.name+".png"))
			pct := 100 * float64(st.differing) / float64(st.pixels)
			t.Logf("%-9s vs %-7s: max diff %d, %d of %d pixels differ (%.4f%%), max dE2000 %.3f",
				s.name, ref.name, st.maxDiff, st.differing, st.pixels, pct, st.maxDE)
			if st.maxDiff > 1 || pct > ref.maxPct {
				t.Errorf("%s vs %s: max diff %d (want at most 1), %.4f%% differ (want at most %v%%)",
					s.name, ref.name, st.maxDiff, pct, ref.maxPct)
			}
		}
	}
}

// lab converts an sRGB pixel to CIE Lab, D65 white.
func lab(px []uint8) [3]float64 {
	var lin [3]float64
	for c := range 3 {
		v := float64(px[c]) / 255
		if v <= 0.04045 {
			lin[c] = v / 12.92
		} else {
			lin[c] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	m := [9]float64{0.4124564, 0.3575761, 0.1804375, 0.2126729, 0.7151522, 0.0721750, 0.0193339, 0.1191920, 0.9503041}
	xyz := apply(m, lin)
	f := func(t float64) float64 {
		if t > 216.0/24389 {
			return math.Cbrt(t)
		}
		return (24389.0/27*t + 16) / 116
	}
	fx, fy, fz := f(xyz[0]/0.95047), f(xyz[1]), f(xyz[2]/1.08883)
	return [3]float64{116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)}
}

// deltaE2000 is CIEDE2000 (Sharma, Wu and Dalal, 2005).
func deltaE2000(x, y [3]float64) float64 {
	const p25 = 6103515625.0 // 25^7
	rad := func(d float64) float64 { return d * math.Pi / 180 }
	sq := func(v float64) float64 { return v * v }
	c1, c2 := math.Hypot(x[1], x[2]), math.Hypot(y[1], y[2])
	cm7 := math.Pow((c1+c2)/2, 7)
	g := 0.5 * (1 - math.Sqrt(cm7/(cm7+p25)))
	a1, a2 := (1+g)*x[1], (1+g)*y[1]
	cp1, cp2 := math.Hypot(a1, x[2]), math.Hypot(a2, y[2])
	hue := func(b, a float64) float64 {
		if b == 0 && a == 0 {
			return 0
		}
		h := math.Atan2(b, a) * 180 / math.Pi
		if h < 0 {
			h += 360
		}
		return h
	}
	h1, h2 := hue(x[2], a1), hue(y[2], a2)
	dl, dc := y[0]-x[0], cp2-cp1
	dh, hm := 0.0, h1+h2
	if cp1*cp2 != 0 {
		dh = h2 - h1
		if dh > 180 {
			dh -= 360
		} else if dh < -180 {
			dh += 360
		}
		switch {
		case math.Abs(h1-h2) <= 180:
			hm = (h1 + h2) / 2
		case h1+h2 < 360:
			hm = (h1 + h2 + 360) / 2
		default:
			hm = (h1 + h2 - 360) / 2
		}
	}
	dH := 2 * math.Sqrt(cp1*cp2) * math.Sin(rad(dh/2))
	lm, cpm := (x[0]+y[0])/2, (cp1+cp2)/2
	t := 1 - 0.17*math.Cos(rad(hm-30)) + 0.24*math.Cos(rad(2*hm)) + 0.32*math.Cos(rad(3*hm+6)) - 0.20*math.Cos(rad(4*hm-63))
	cpm7 := math.Pow(cpm, 7)
	rt := -math.Sin(rad(60*math.Exp(-sq((hm-275)/25)))) * 2 * math.Sqrt(cpm7/(cpm7+p25))
	sl := 1 + 0.015*sq(lm-50)/math.Sqrt(20+sq(lm-50))
	sc, sh := 1+0.045*cpm, 1+0.015*cpm*t
	return math.Sqrt(sq(dl/sl) + sq(dc/sc) + sq(dH/sh) + rt*(dc/sc)*(dH/sh))
}

func TestDeltaE2000(t *testing.T) {
	// Pairs from the Sharma test data. scikit-image gives the same values.
	for _, c := range []struct {
		a, b [3]float64
		want float64
	}{
		{[3]float64{50, 2.6772, -79.7751}, [3]float64{50, 0, -82.7485}, 2.0425},
		{[3]float64{50, 3.1571, -77.2803}, [3]float64{50, 0, -82.7485}, 2.8615},
		{[3]float64{50, 2.8361, -74.02}, [3]float64{50, 0, -82.7485}, 3.4412},
		{[3]float64{50, -1, 2}, [3]float64{50, 0, 0}, 2.3669},
		{[3]float64{50, 2.5, 0}, [3]float64{73, 25, -18}, 27.1492},
		{[3]float64{60.2574, -34.0099, 36.2677}, [3]float64{60.4626, -34.1751, 39.4387}, 1.2644},
	} {
		if got := deltaE2000(c.a, c.b); math.Abs(got-c.want) > 1e-4 {
			t.Errorf("%v %v: got %.4f, want %.4f", c.a, c.b, got, c.want)
		}
	}
}

package dither

import "math"

// Pre-processing on linear RGB pixels, ported from tone_map.rs and anchor.rs.

func luminance(c [3]float64) float64 {
	y := srgbToXYZ[1]
	return float64(float64(y[0]*c[0])+float64(y[1]*c[1])) + float64(y[2]*c[2])
}

func scalePixel(c *[3]float64, s float64) {
	for i := range c {
		c[i] = clamp(c[i]*s, 0, 1)
	}
}

func applyExposure(px [][3]float64, factor float64) {
	if math.Abs(factor-1) < 1e-9 {
		return
	}
	for i := range px {
		scalePixel(&px[i], factor)
	}
}

func adjustSaturation(px [][3]float64, factor float64) {
	if math.Abs(factor-1) < 1e-9 {
		return
	}
	for i, c := range px {
		o := rgbToOklab(c)
		px[i] = oklabToRGB(oklab{o.l, clamp(o.a*factor, -1, 1), clamp(o.b*factor, -1, 1)})
	}
}

func applyShadowsHighlights(px [][3]float64, shadows, highlights float64) {
	if shadows <= 0 && highlights <= 0 {
		return
	}
	shadows, highlights = clamp(shadows, 0, 1), clamp(highlights, 0, 1)
	for i, c := range px {
		y := luminance(c)
		if y <= 1e-6 {
			continue
		}
		g := linearFractionToSrgb(y)
		var gp float64
		if g <= 0.5 {
			gp = 0.5 * libmPow(g/0.5, 1-shadows)
		} else {
			gp = 0.5 + float64(0.5*libmPow((g-0.5)/0.5, 1+highlights))
		}
		scalePixel(&px[i], clamp(srgbFractionToLinear(gp)/y, 0, 1e6))
	}
}

// compressDynamicRange lifts the black point onto the palette's darkest entry (tone).
func compressDynamicRange(px [][3]float64, pal [][3]float64, strength float64) {
	if strength <= 0 {
		return
	}
	black, white := math.Inf(1), math.Inf(-1)
	for _, c := range pal {
		y := luminance(c)
		black, white = rustMin(black, y), rustMax(white, y)
	}
	rng := white - black
	if rng <= 0 {
		return
	}
	for i, c := range px {
		y := luminance(c)
		compressed := black + float64(y*rng)
		target := y + float64(strength*(compressed-y))
		if y > 1e-6 {
			scalePixel(&px[i], clamp(target/y, 0, 1e6))
			continue
		}
		t := black * strength
		if m := rustMax(rustMax(c[0], c[1]), c[2]); m > 1e-12 {
			scalePixel(&px[i], t/m)
		} else {
			px[i] = [3]float64{t, t, t}
		}
	}
}

// rustMin and rustMax ignore NaN like Rust f64::min and f64::max.
func rustMin(a, b float64) float64 {
	if a < b || math.IsNaN(b) {
		return a
	}
	return b
}

func rustMax(a, b float64) float64 {
	if a > b || math.IsNaN(b) {
		return a
	}
	return b
}

func lerp3(a, b [3]float64, t float64) [3]float64 {
	return [3]float64{a[0] + float64(t*(b[0]-a[0])), a[1] + float64(t*(b[1]-a[1])), a[2] + float64(t*(b[2]-a[2]))}
}

func dot3(a, b [3]float64) float64 {
	return float64(float64(a[0]*b[0])+float64(a[1]*b[1])) + float64(a[2]*b[2])
}

func sub3(a, b [3]float64) [3]float64 { return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

// gamutCompress blends out-of-gamut pixels toward the nearest palette edge in OKLab.
func gamutCompress(px [][3]float64, pal [][3]float64, strength float64) {
	if strength <= 0 {
		return
	}
	type edge struct{ aLab, bLab, aLin, bLin [3]float64 }
	labs := make([][3]float64, len(pal))
	for i, c := range pal {
		o := rgbToOklab(c)
		labs[i] = [3]float64{o.l, o.a, o.b}
	}
	var edges []edge
	for i := range pal {
		for j := i + 1; j < len(pal); j++ {
			edges = append(edges, edge{labs[i], labs[j], pal[i], pal[j]})
		}
	}
	for i, c := range px {
		o := rgbToOklab(c)
		p := [3]float64{o.l, o.a, o.b}
		bestD, target := math.Inf(1), c
		for _, e := range edges {
			t := 0.0
			ed := sub3(e.bLab, e.aLab)
			if l2 := dot3(ed, ed); !(l2 < 1e-10) {
				t = clamp(dot3(sub3(p, e.aLab), ed)/l2, 0, 1)
			}
			d := sub3(p, lerp3(e.aLab, e.bLab, t))
			if dd := dot3(d, d); dd < bestD {
				bestD, target = dd, lerp3(e.aLin, e.bLin, t)
			}
		}
		s := clamp((math.Sqrt(bestD)-gamutLo)/(gamutHi-gamutLo), 0, 1)
		blend := float64(float64(s*s)*(3.0-float64(2.0*s))) * strength
		for k := range c {
			px[i][k] = clamp(c[k]+float64(blend*(target[k]-c[k])), 0, 1)
		}
	}
}

// Rust rounds these constant expressions step by step, so they are variables here.
var (
	gamutLo, gamutHi = 0.15, 0.45
	snapDistance     = 1e-9
	snapDistance2    = snapDistance * snapDistance
)

const localRadius = 25.0

// anchor moves each named ink's nominal onto its appearance (anchor.rs).
type anchor struct {
	source   lab
	residual [3]float64
	target   [3]float64
}

// anchorMapping returns nil when no named ink's appearance differs from its nominal.
func anchorMapping(p Palette) []anchor {
	var locals []anchor
	active := false
	for i, e := range p.entries {
		if !e.isInk() {
			continue
		}
		tl := linearRGB(p.srgb[i])
		src := linearToLab(linearRGB(e.nominal))
		dst := linearToLab(tl)
		r := [3]float64{dst.l - src.l, dst.a - src.a, dst.b - src.b}
		for _, v := range r {
			active = active || math.Abs(v) > 1e-9
		}
		locals = append(locals, anchor{src, r, tl})
	}
	if !active {
		return nil
	}
	for _, rgb := range [][3]uint8{{0, 0, 0}, {255, 255, 255}} {
		named := false
		for _, e := range p.entries {
			named = named || (e.isInk() && e.nominal == rgb)
		}
		if !named {
			lin := linearRGB(rgb)
			locals = append(locals, anchor{linearToLab(lin), [3]float64{}, lin})
		}
	}
	return locals
}

func anchorMap(px [][3]float64, locals []anchor) {
	w0 := 1.0 / (localRadius * localRadius * localRadius * localRadius)
pixels:
	for i, c := range px {
		x := linearToLab(c)
		wsum := w0
		var shift [3]float64
		for _, a := range locals {
			d2 := float64(float64(sq(x.l-a.source.l))+float64(sq(x.a-a.source.a))) + float64(sq(x.b-a.source.b))
			if d2 < snapDistance2 {
				px[i] = a.target
				continue pixels
			}
			w := 1.0 / float64(d2*d2)
			wsum += w
			for k, r := range a.residual {
				shift[k] += float64(w * r)
			}
		}
		l := labToLinear(lab{x.l + shift[0]/wsum, x.a + shift[1]/wsum, x.b + shift[2]/wsum})
		px[i] = [3]float64{clamp(l[0], 0, 1), clamp(l[1], 0, 1), clamp(l[2], 0, 1)}
	}
}

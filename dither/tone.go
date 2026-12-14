package dither

import "math"

func luminance(c [3]float64) float64 { return dot(&srgbToXYZ[1], c[0], c[1], c[2]) }

// scalePixel multiplies c by s and clamps each channel to 0..1.
func scalePixel(c *[3]float64, s float64) {
	for i := range c {
		c[i] = clamp(c[i]*s, 0, 1)
	}
}

// applyExposure scales each pixel by factor. A factor of 1 changes nothing.
func applyExposure(px [][3]float64, factor float64) {
	if math.Abs(factor-1) < 1e-9 {
		return
	}
	for i := range px {
		scalePixel(&px[i], factor)
	}
}

// adjustSaturation scales the Oklab a and b of each pixel by factor. A factor
// of 1 changes nothing.
func adjustSaturation(px [][3]float64, factor float64) {
	if math.Abs(factor-1) < 1e-9 {
		return
	}
	for i, c := range px {
		o := rgbToOklab(c)
		px[i] = oklabToRGB(oklab{o.l, clamp(o.a*factor, -1, 1), clamp(o.b*factor, -1, 1)})
	}
}

// applyShadowsHighlights lifts the shadows and darkens the highlights of each
// pixel with a power curve on its sRGB luminance. Each strength is clamped to
// 0..1.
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

// compressDynamicRange moves the luminance of each pixel into the luminance
// range of pal, by strength.
func compressDynamicRange(px [][3]float64, pal [][3]float64, strength float64) {
	if strength <= 0 {
		return
	}
	// Step 1: Find the luminance range of the palette.
	black, white := math.Inf(1), math.Inf(-1)
	for _, c := range pal {
		y := luminance(c)
		black, white = rustMin(black, y), rustMax(white, y)
	}
	rng := white - black
	if rng <= 0 {
		return
	}
	// Step 2: Scale each pixel to its target luminance.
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

// rustMin gives the smaller of a and b, or the other value when one is NaN, as
// Rust f64::min does.
func rustMin(a, b float64) float64 {
	if a < b || math.IsNaN(b) {
		return a
	}
	return b
}

// rustMax gives the larger of a and b, or the other value when one is NaN, as
// Rust f64::max does.
func rustMax(a, b float64) float64 {
	if a > b || math.IsNaN(b) {
		return a
	}
	return b
}

// lerp3 gives a + t(b - a) for each channel.
func lerp3(a, b [3]float64, t float64) [3]float64 {
	return [3]float64{a[0] + float64(t*(b[0]-a[0])), a[1] + float64(t*(b[1]-a[1])), a[2] + float64(t*(b[2]-a[2]))}
}

func dot3(a, b [3]float64) float64 { return dot(&a, b[0], b[1], b[2]) }

func sub3(a, b [3]float64) [3]float64 { return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

type gamutEdge struct {
	aLab, ed, aLin, bLin [3]float64
	l2                   float64
}

// gamutEdges gives each palette pair as an Oklab segment with its vector and squared length.
func gamutEdges(pal [][3]float64) []gamutEdge {
	labs := make([][3]float64, len(pal))
	for i, c := range pal {
		o := rgbToOklab(c)
		labs[i] = [3]float64{o.l, o.a, o.b}
	}
	var edges []gamutEdge
	for i := range pal {
		for j := i + 1; j < len(pal); j++ {
			ed := sub3(labs[j], labs[i])
			edges = append(edges, gamutEdge{labs[i], ed, pal[i], pal[j], dot3(ed, ed)})
		}
	}
	return edges
}

// nearestEdge gives the squared distance, index and position of the edge nearest to p.
// It stops at the first edge closer than inside, where the blend is 0.
func nearestEdge(edges []gamutEdge, p [3]float64, inside float64) (bestD float64, best int, bestT float64) {
	bestD, best = math.Inf(1), -1
	for k := range edges {
		e := &edges[k]
		t := 0.0
		if !(e.l2 < 1e-10) {
			t = clamp(dot3(sub3(p, e.aLab), e.ed)/e.l2, 0, 1)
		}
		d := sub3(p, [3]float64{e.aLab[0] + float64(t*e.ed[0]), e.aLab[1] + float64(t*e.ed[1]), e.aLab[2] + float64(t*e.ed[2])})
		if dd := dot3(d, d); dd < bestD {
			bestD, best, bestT = dd, k, t
			if dd <= inside {
				break
			}
		}
	}
	return bestD, best, bestT
}

// gamutCompress moves each pixel toward the nearest palette edge in Oklab, by
// strength. A pixel within gamutLo of an edge does not move.
func gamutCompress(px [][3]float64, pal [][3]float64, strength float64) {
	if strength <= 0 {
		return
	}
	edges := gamutEdges(pal)
	inside := float64(gamutLo*gamutLo) * (1 - 1e-12)
	for i, c := range px {
		o := rgbToOklab(c)
		bestD, best, bestT := nearestEdge(edges, [3]float64{o.l, o.a, o.b}, inside)
		target := c
		if best >= 0 {
			target = lerp3(edges[best].aLin, edges[best].bLin, bestT)
		}
		s := clamp((math.Sqrt(bestD)-gamutLo)/(gamutHi-gamutLo), 0, 1)
		blend := float64(float64(s*s)*(3.0-float64(2.0*s))) * strength
		for k := range c {
			px[i][k] = clamp(c[k]+float64(blend*(target[k]-c[k])), 0, 1)
		}
	}
}

var (
	gamutLo, gamutHi = 0.15, 0.45
	snapDistance     = 1e-9
	snapDistance2    = snapDistance * snapDistance
)

const localRadius = 25.0

type anchor struct {
	source   lab
	residual [3]float64
	target   [3]float64
}

// anchorMapping gives an anchor for each ink: its nominal colour, its shift to
// its appearance and its target. It adds black and white when no ink names
// them, and gives nil when no ink shifts.
func anchorMapping(p Palette) []anchor {
	// Step 1: Find the shift of each ink from its nominal colour.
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
	// Step 2: Add black and white with no shift when no ink names them.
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

// anchorMap shifts each pixel in Lab by the inverse-distance weights of the
// anchor shifts. A pixel on an anchor takes the anchor target.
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

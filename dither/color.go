package dither

import "math"

// Colour space math, ported from color_space.rs, lab.rs and color_space_lab.rs.
//
// Floating point follows the Rust core step by step. Each product that feeds an add is
// wrapped in float64(...) so that the Go compiler cannot fuse it into an FMA. Constant
// expressions that Rust rounds at each step are computed at run time for the same reason.

var (
	gamma    = 2.4
	invGamma = 1 / gamma
)

func clamp(v, lo, hi float64) float64 {
	// Same as Rust f64::clamp: NaN passes through.
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// toByte is Rust `v.round() as u8`: round half away from zero, saturate, NaN to 0.
func toByte(v float64) uint8 {
	switch {
	case !(v > 0):
		return 0
	case v >= 255:
		return 255
	}
	return uint8(math.Round(v))
}

func srgbFractionToLinear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return libmPow((v+0.055)/1.055, gamma)
}

func linearFractionToSrgb(l float64) float64 {
	if l <= 0.0031308 {
		return l * 12.92
	}
	return float64(1.055*libmPow(l, invGamma)) - 0.055
}

func linearToByte(l float64) uint8 { return toByte(float64(linearFractionToSrgb(l) * 255.0)) }

// srgbLUT maps an sRGB byte to linear light.
var srgbLUT = func() (t [256]float64) {
	for v := range t {
		t[v] = srgbFractionToLinear(float64(v) / 255.0)
	}
	return t
}()

func linearRGB(c [3]uint8) [3]float64 {
	return [3]float64{srgbLUT[c[0]], srgbLUT[c[1]], srgbLUT[c[2]]}
}

type mat3 [3][3]float64

func (m *mat3) mul(v [3]float64) [3]float64 {
	var r [3]float64
	for i := range r {
		r[i] = float64(float64(m[i][0]*v[0])+float64(m[i][1]*v[1])) + float64(m[i][2]*v[2])
	}
	return r
}

func (m *mat3) invert() mat3 {
	a, b, c := m[0][0], m[0][1], m[0][2]
	d, e, f := m[1][0], m[1][1], m[1][2]
	g, h, i := m[2][0], m[2][1], m[2][2]
	p := func(x, y, z, w float64) float64 { return float64(x*y) - float64(z*w) }
	det := float64(float64(a*p(e, i, f, h))-float64(b*p(d, i, f, g))) + float64(c*p(d, h, e, g))
	return mat3{
		{p(e, i, f, h) / det, p(c, h, b, i) / det, p(b, f, c, e) / det},
		{p(f, g, d, i) / det, p(a, i, c, g) / det, p(c, d, a, f) / det},
		{p(d, h, e, g) / det, p(b, g, a, h) / det, p(a, e, b, d) / det},
	}
}

// CIELAB, D65.

type lab struct{ l, a, b float64 }

var (
	srgbToXYZ = mat3{
		{0.412_456_4, 0.357_576_1, 0.180_437_5},
		{0.212_672_9, 0.715_152_2, 0.072_175_0},
		{0.019_333_9, 0.119_192_0, 0.950_304_1},
	}
	xyzToSRGB = srgbToXYZ.invert()
	d65       = [3]float64{
		srgbToXYZ[0][0] + srgbToXYZ[0][1] + srgbToXYZ[0][2],
		srgbToXYZ[1][0] + srgbToXYZ[1][1] + srgbToXYZ[1][2],
		srgbToXYZ[2][0] + srgbToXYZ[2][1] + srgbToXYZ[2][2],
	}
	labEpsilon      = 216.0 / 24_389.0
	labKappa        = 24_389.0 / 27.0
	labKappaEpsilon = labKappa * labEpsilon
)

func xyzToLab(xyz [3]float64) lab {
	f := func(t float64) float64 {
		if t > labEpsilon {
			return libmCbrt(t)
		}
		return (float64(labKappa*t) + 16.0) / 116.0
	}
	fx, fy, fz := f(xyz[0]/d65[0]), f(xyz[1]/d65[1]), f(xyz[2]/d65[2])
	return lab{float64(116.0*fy) - 16.0, 500.0 * (fx - fy), 200.0 * (fy - fz)}
}

func labToXYZ(c lab) [3]float64 {
	fy := (c.l + 16.0) / 116.0
	fx := fy + c.a/500.0
	fz := fy - c.b/200.0
	finv := func(f float64) float64 {
		if f3 := float64(f*f) * f; f3 > labEpsilon {
			return f3
		}
		return (float64(116.0*f) - 16.0) / labKappa
	}
	y := c.l / labKappa
	if c.l > labKappaEpsilon {
		y = float64(fy*fy) * fy
	}
	return [3]float64{finv(fx) * d65[0], y * d65[1], finv(fz) * d65[2]}
}

func linearToLab(c [3]float64) lab { return xyzToLab(srgbToXYZ.mul(c)) }
func labToLinear(c lab) [3]float64 { return xyzToSRGB.mul(labToXYZ(c)) }

func labToSRGB(c lab) [3]uint8 {
	l := labToLinear(c)
	return [3]uint8{linearToByte(clamp(l[0], 0, 1)), linearToByte(clamp(l[1], 0, 1)), linearToByte(clamp(l[2], 0, 1))}
}

func sq(v float64) float64 { return v * v }

func deltaE76(x, y lab) float64 {
	return math.Sqrt(float64(float64(sq(x.l-y.l))+float64(sq(x.a-y.a))) + float64(sq(x.b-y.b)))
}

// OKLab.

type oklab struct{ l, a, b float64 }

var (
	mRGBToLMS = mat3{
		{0.4122214708, 0.5363325363, 0.0514459929},
		{0.2119034982, 0.6806995451, 0.1073969566},
		{0.0883024619, 0.2817188376, 0.6299787005},
	}
	mLMSToLab = mat3{
		{0.2104542553, 0.7936177850, -0.0040720468},
		{1.9779984951, -2.4285922050, 0.4505937099},
		{0.0259040371, 0.7827717662, -0.8086757660},
	}
	mLabToLMS = mat3{
		{1.0, 0.3963377774, 0.2158037573},
		{1.0, -0.1055613458, -0.0638541728},
		{1.0, -0.0894841775, -1.2914855480},
	}
	mLMSToRGB = mat3{
		{4.0767416621, -3.3077115913, 0.2309699292},
		{-1.2684380046, 2.6097574011, -0.3413193965},
		{-0.0041960863, -0.7034186147, 1.7076147010},
	}
)

// wab is the chromatic axes weight for matching (WAB in color_space_lab.rs).
const wab = 1.5

func rgbToOklab(c [3]float64) oklab {
	lms := mRGBToLMS.mul(c)
	r := mLMSToLab.mul([3]float64{libmCbrt(lms[0]), libmCbrt(lms[1]), libmCbrt(lms[2])})
	return oklab{r[0], r[1], r[2]}
}

// oklabToRGB returns linear RGB clamped to [0, 1].
func oklabToRGB(c oklab) [3]float64 {
	q := mLabToLMS.mul([3]float64{c.l, c.a, c.b})
	for i, v := range q {
		q[i] = float64(v*v) * v
	}
	r := mLMSToRGB.mul(q)
	return [3]float64{clamp(r[0], 0, 1), clamp(r[1], 0, 1), clamp(r[2], 0, 1)}
}

// nearest returns the index of the closest palette colour by weighted OKLab distance.
func nearest(px oklab, pal []oklab) int {
	best, bestDist := 0, math.Inf(1)
	const wabSq = wab * wab
	for i, p := range pal {
		dl, da, db := px.l-p.l, px.a-p.a, px.b-p.b
		d := float64(dl*dl) + float64(wabSq*(float64(da*da)+float64(db*db)))
		if d < bestDist {
			best, bestDist = i, d
		}
	}
	return best
}

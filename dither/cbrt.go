package dither

import (
	"math"
	"math/bits"
)

// libmCbrt is the correctly rounded cube root that Rust links from compiler-builtins:
// a port of CORE-MATH binary64 cbrt (Copyright (c) 2021-2022 Alexei Sibidanov, MIT
// License), as ported to Rust by Trevor Gross. Only rounding to nearest is kept.
func libmCbrt(x float64) float64 {
	escale := [3]float64{1.0, 0x1.428a2f98d728bp+0, 0x1.965fea53d6e3dp+0}
	const (
		c0c = 0x1.1b0babccfef9cp-1
		c1c = 0x1.2c9a3e94d1da5p-1
		c2c = -0x1.4dc30b1a1ddbap-3
		c3c = 0x1.7a8d3e4ec9b07p-6
		u0  = 0x1.5555555555555p-2
		u1  = 0x1.c71c71c71c71cp-3
		off = 0x1p-53
	)
	rsc := [6]float64{1.0, -1.0, 0.5, -0.5, 0.25, -0.25}

	hx := math.Float64bits(x)
	mant := hx & (1<<52 - 1)
	sign := hx >> 63
	e := uint32(hx>>52) & 0x7ff
	if (e+1)&0x7ff < 2 {
		ix := hx &^ (1 << 63)
		if e == 0x7ff || ix == 0 {
			return x + x
		}
		nz := uint32(bits.LeadingZeros64(ix)) - 11 // subnormal
		mant <<= nz
		mant &= 1<<52 - 1
		e -= nz - 1
	}
	e += 3072
	cvt1 := mant | 0x3ff<<52
	et, it := e/3, e%3
	// 2^(3k+it) <= x < 2^(3k+it+1)
	zz := math.Float64frombits((cvt1 + uint64(it)<<52) | sign<<63)
	isc := math.Float64frombits(math.Float64bits(escale[it]) | sign<<63)
	z := math.Float64frombits(cvt1)

	r := 1.0 / z
	rr := r * rsc[it<<1|uint32(sign)]
	z2 := z * z
	c0 := c0c + float64(z*c1c)
	c2 := c2c + float64(z*c3c)
	y := c0 + float64(z2*c2)
	y2 := y * y
	h := float64(y2*float64(y*r)) - 1.0
	y -= float64(float64(h*y) * (u0 - float64(u1*h)))
	y = float64(y * isc)

	// One more Newton step with y^3 to about 106 bits.
	y2 = y * y
	y2l := math.FMA(y, y, -y2)
	// float64() on a product stops the arm64 compiler from fusing it into a later add or
	// subtract (one FMA rounding instead of two); CORE-MATH needs both roundings.
	y3 := float64(y2 * y)
	y3l := math.FMA(y, y2, -y3) + float64(y*y2l)
	h = float64(((y3 - zz) + y3l) * rr)
	dy := float64(h * float64(y*u0))
	y1 := y - dy
	dy = (y - y1) - dy

	ady := math.Abs(dy)
	ady0 := math.Abs(ady - off)
	ady1 := math.Abs(ady - (0x1p-52 + off))
	if ady0 < 0x1p-75 || ady1 < 0x1p-75 {
		y2 = y1 * y1
		y2l = math.FMA(y1, y1, -y2)
		y3 = float64(y2 * y1)
		y3l = math.FMA(y1, y2, -y3) + float64(y1*y2l)
		h = float64(((y3 - zz) + y3l) * rr)
		dy = float64(h * float64(y1*u0))
		y = y1 - dy
		dy = (y1 - y) - dy
		y1 = y
		ady = math.Abs(dy)
		ady0 = math.Abs(ady - off)
		ady1 = math.Abs(ady - (0x1p-52 + off))
		if ady0 < 0x1p-98 || ady1 < 0x1p-98 {
			switch math.Abs(zz) {
			case 0x1.9b78223aa307cp+1:
				y1 = math.Copysign(0x1.79d15d0e8d59cp+0, zz)
			case 0x1.a202bfc89ddffp+2:
				y1 = math.Copysign(0x1.de87aa837820fp+0, zz)
			}
		}
	}

	cvt3 := math.Float64bits(y1) + uint64(et-342-1023)<<52
	m0 := cvt3 << 30
	m1 := m0 >> 63
	if m0^m1 <= 1<<30 {
		cvt4 := (math.Float64bits(y1) + 164<<15) & 0xffffffffffff0000
		if math.Abs((math.Float64frombits(cvt4)-y1)-dy) < 0x1p-60 || math.Abs(zz) == 1.0 {
			cvt3 = (cvt3 + 1<<15) & 0xffffffffffff0000
		}
	}
	return math.Float64frombits(cvt3)
}

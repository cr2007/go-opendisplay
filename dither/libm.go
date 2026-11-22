package dither

import "math"

// The Rust core calls the system libm for pow and exp (cbrt comes from compiler-builtins,
// see cbrt.go). The golden files come from glibc 2.43 on x86-64 with FMA, so this file
// ports the glibc pow and exp exactly. glibc uses the ARM optimized-routines code
// (e_pow.c, e_exp.c, MIT License) and selects its FMA build on CPUs with FMA, where GCC
// contracts a*b+c. math.FMA marks each contracted step; float64(...) marks each step
// that GCC rounds separately.

const (
	expTableBits = 7
	expN         = 1 << expTableBits
	expInvLn2N   = 0x1.71547652b82fep0 * expN
	expNegLn2hiN = -0x1.62e42fefa0000p-8
	expNegLn2loN = -0x1.cf79abc9e3b3ap-47
	expShift     = 0x1.8p52
	expC2        = 0x1.ffffffffffdbdp-2
	expC3        = 0x1.555555555543cp-3
	expC4        = 0x1.55555cf172b91p-5
	expC5        = 0x1.1111167a4d017p-7

	powLn2hi = 0x1.62e42fefa3800p-1
	powLn2lo = 0x1.ef35793c76730p-45
	powOff   = 0x3fe6955500000000
)

var powA = [7]float64{
	-0x1p-1,
	0x1.555555555556p-2 * -2,
	-0x1.0000000000006p-2 * -2,
	0x1.999999959554ep-3 * 4,
	-0x1.555555529a47ap-3 * 4,
	0x1.2495b9b4845e9p-3 * -8,
	-0x1.0002b8b263fc3p-3 * -8,
}

// powLog returns log(x) as hi + lo, for the bit pattern ix of a normal positive x.
func powLog(ix uint64) (hi, lo float64) {
	tmp := ix - powOff
	i := (tmp >> (52 - 7)) % 128
	k := int64(tmp) >> 52
	z := math.Float64frombits(ix - tmp&(0xfff<<52))
	kd := float64(k)
	invc, logc, logctail := powLogTab[i][0], powLogTab[i][1], powLogTab[i][2]
	r := math.FMA(z, invc, -1.0)
	t1 := math.FMA(kd, powLn2hi, logc)
	t2 := t1 + r
	lo1 := math.FMA(kd, powLn2lo, logctail)
	lo2 := t1 - t2 + r
	ar := float64(powA[0] * r)
	ar2 := float64(r * ar)
	ar3 := float64(r * ar2)
	h := t2 + ar2
	lo3 := math.FMA(ar, r, -ar2)
	lo4 := t2 - h + ar2
	q := math.FMA(ar2, math.FMA(ar2, math.FMA(r, powA[6], powA[5]), math.FMA(r, powA[4], powA[3])),
		math.FMA(r, powA[2], powA[1]))
	l := math.FMA(ar3, q, lo1+lo2+lo3+lo4)
	y := h + l
	return y, h - y + l
}

// expCore returns e^(x + xtail) for |x| in [2^-54, 512).
func expCore(x, xtail float64) float64 {
	kd := math.FMA(expInvLn2N, x, expShift)
	ki := math.Float64bits(kd)
	kd -= expShift
	r := math.FMA(kd, expNegLn2loN, math.FMA(kd, expNegLn2hiN, x)) + xtail
	idx := 2 * (ki % expN)
	tail := math.Float64frombits(expTab[idx])
	scale := math.Float64frombits(expTab[idx+1] + ki<<(52-expTableBits))
	r2 := float64(r * r)
	tmp := math.FMA(float64(r2*r2), math.FMA(r, expC5, expC4), math.FMA(r2, math.FMA(r, expC3, expC2), tail+r))
	return math.FMA(scale, tmp, scale)
}

func inExpRange(x float64) bool {
	a := math.Abs(x)
	return a >= 0x1p-54 && a < 512
}

func libmExp(x float64) float64 {
	if a := math.Abs(x); a < 0x1p-54 {
		return 1.0 + x
	}
	if !inExpRange(x) {
		return math.Exp(x) // shortcut: glibc special cases not ported; this package never needs |x| >= 512.
	}
	return expCore(x, 0)
}

// libmPow returns x**y like glibc pow for finite x > 0.
func libmPow(x, y float64) float64 {
	ix, iy := math.Float64bits(x), math.Float64bits(y)
	topx, topy := ix>>52, (iy>>52)&0x7ff
	if topx-1 >= 0x7ff-1 || topy-0x3be >= 0x43e-0x3be || x == 1 {
		// shortcut: zero, negative, subnormal or non-finite x, and tiny or huge y, use Go.
		// glibc gives the same exact results for the cases this package hits (0 and 1).
		return math.Pow(x, y)
	}
	hi, lo := powLog(ix)
	ehi := float64(y * hi)
	elo := math.FMA(y, lo, math.FMA(y, hi, -ehi))
	if math.Abs(ehi) < 0x1p-54 {
		return 1.0 + ehi
	}
	if !inExpRange(ehi) {
		return math.Exp(ehi) // shortcut: glibc special cases for results below 2^-738 not ported.
	}
	return expCore(ehi, elo)
}

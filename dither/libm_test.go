package dither

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

// Values from glibc 2.43 pow and exp (x86-64, FMA build), read through ctypes. The
// powHardVectors are inputs where glibc is not correctly rounded.
var powVectors = [][3]float64{
	{0x1.cbb6c48dcbce0p-12, 0x1.3333333333333p+1, 0x1.2ba06d4c66f13p-27},
	{0x1.97939c8faa42dp-10, 0x1.aaaaaaaaaaaabp-2, 0x1.14d5f37ebfcbap-4},
	{0x1.9f54799ad7f1ep-20, 0x1.3333333333333p-1, 0x1.563dadfda9c8dp-12},
	{0x1.6d7d1b6cd17a3p-10, 0x1.4cccccccccccdp+0, 0x1.96b0cc23bab4ap-13},
	{0x1.bb42951af457bp-18, 0x1.3333333333333p+1, 0x1.a01c4f244f2e3p-42},
	{0x1.5a24940faff61p-11, 0x1.aaaaaaaaaaaabp-2, 0x1.837d1304f772bp-5},
	{0x1.3c537ed1f3e8cp-11, 0x1.3333333333333p-1, 0x1.7f855a3a846e8p-7},
	{0x1.579404d6a7da5p-18, 0x1.4cccccccccccdp+0, 0x1.1c69b3cd65c59p-23},
	{0x1.a40f150801864p-4, 0x1.3333333333333p+1, 0x1.152ddc66bd7a3p-8},
	{0x1.e0694ab0c7467p-7, 0x1.aaaaaaaaaaaabp-2, 0x1.608f00a16c289p-3},
	{0x1.b4887f0b521e9p-20, 0x1.3333333333333p-1, 0x1.609e98b1140b8p-12},
	{0x1.5ddf1899419f2p-9, 0x1.4cccccccccccdp+0, 0x1.d90fe19161fbcp-12},
	{0x1.f08110ad9dcb0p-22, 0x1.3333333333333p+1, 0x1.686ef1a09b7f0p-51},
	{0x1.376b477ac737ep-11, 0x1.aaaaaaaaaaaabp-2, 0x1.72ca987950180p-5},
	{0x1.13f3047ec0c31p-3, 0x1.3333333333333p-1, 0x1.339bff423e9e3p-2},
	{0x1.ebb2d3ba35218p-3, 0x1.4cccccccccccdp+0, 0x1.407c85140ed26p-3},
	{0x1.9d74c4222f785p-6, 0x1.3333333333333p+1, 0x1.32840253dd704p-13},
	{0x1.75f919ebed8a6p-3, 0x1.aaaaaaaaaaaabp-2, 0x1.f83125fd89066p-2},
	{0x1.c5604f8a822ccp-19, 0x1.3333333333333p-1, 0x1.116011c2cdd79p-11},
	{0x1.6dbd1f5440ebfp-19, 0x1.4cccccccccccdp+0, 0x1.f523e7f97016dp-25},
	{0x1.a318ceff93a27p-12, 0x1.3333333333333p+1, 0x1.dff2d8ec13b97p-28},
	{0x1.50695dff67deep-15, 0x1.aaaaaaaaaaaabp-2, 0x1.e2704768a12bdp-7},
	{0x1.b79db33b53675p-14, 0x1.3333333333333p-1, 0x1.0c5dca6a7c600p-8},
	{0x1.29f9ca7fa21b4p-10, 0x1.4cccccccccccdp+0, 0x1.37dcceebecc3ap-13},
}

var powHardVectors = [][2]float64{ // x, glibc pow(x, 1/2.4)
	{0x1.b2b92974b3abep-19, 0x1.522e1148c3f31p-8},
	{0x1.859334317533ep-11, 0x1.970d0ac6b95fbp-5},
	{0x1.0a4bb40453162p-11, 0x1.5b6128ababcd3p-5},
	{0x1.c530582bf0ffdp-14, 0x1.6c8db4a8830eep-6},
	{0x1.2339c2c94c31ap-11, 0x1.6893bccb155e4p-5},
	{0x1.d3d229e810be2p-10, 0x1.2533ed7481ccbp-4},
	{0x1.c7d44177ce93cp-6, 0x1.cc6bf86b6ef24p-3},
	{0x1.cac25fb9c2c2dp-17, 0x1.341dbde80d61bp-7},
}

var expVectors = [][2]float64{
	{-0x1.75ebd05297466p+4, 0x1.37b8ae2beed1ep-34},
	{-0x1.2158358578794p+5, 0x1.c41a09c5f8443p-53},
	{-0x1.b477f409422aap+4, 0x1.902039c5fc559p-40},
	{-0x1.29433941257b6p+5, 0x1.501057ec890ddp-54},
	{-0x1.120c559b2ffb4p+5, 0x1.7e6af727fb74ap-50},
	{-0x1.3d1ddf283b96cp+5, 0x1.c17f1c3ca4c85p-58},
	{-0x1.ad9d7507a52dfp+4, 0x1.330a1084b9371p-39},
	{-0x1.a188f7df8e9c9p+2, 0x1.80c6f433e7dfap-10},
	{-0x1.13676d3d0e3c9p+5, 0x1.42ccfb9539501p-50},
	{-0x1.34aebb25abaeep+5, 0x1.427fe0df6776ap-56},
	{-0x1.2180b1eee0d34p+5, 0x1.bb408833b3226p-53},
	{-0x1.6c3a92c85378fp+4, 0x1.1da3fc3de5086p-33},
}

func TestLibmPowExp(t *testing.T) {
	for _, v := range powVectors {
		if got := libmPow(v[0], v[1]); got != v[2] {
			t.Errorf("libmPow(%x, %x) = %x, want %x", v[0], v[1], got, v[2])
		}
	}
	for _, v := range powHardVectors {
		if got := libmPow(v[0], invGamma); got != v[1] {
			t.Errorf("libmPow(%x, 1/2.4) = %x, want %x", v[0], got, v[1])
		}
	}
	for _, v := range expVectors {
		if got := libmExp(v[0]); got != v[1] {
			t.Errorf("libmExp(%x) = %x, want %x", v[0], got, v[1])
		}
	}
}

// TestCbrtCorrectlyRounded checks libmCbrt against exact arithmetic: the result y is
// correct when x lies between the cubes of the midpoints next to y.
func TestCbrtCorrectlyRounded(t *testing.T) {
	cube := func(v float64) *big.Float {
		f := new(big.Float).SetPrec(512).SetFloat64(v)
		return new(big.Float).SetPrec(512).Mul(f, new(big.Float).SetPrec(512).Mul(f, f))
	}
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 3000 {
		x := r.Float64() * math.Pow(10, float64(r.IntN(40)-20))
		if i%2 == 1 {
			x = -x
		}
		y := libmCbrt(x)
		lo := new(big.Float).SetPrec(512).SetFloat64(y)
		hi := new(big.Float).Set(lo)
		// The cube is monotonic, so lo^3 < hi^3 for either sign.
		half := new(big.Float).SetPrec(512).SetFloat64((math.Nextafter(math.Abs(y), math.Inf(1)) - math.Abs(y)) / 2)
		lo.Sub(lo, half)
		hi.Add(hi, half)
		lc, hc := new(big.Float).SetPrec(512), new(big.Float).SetPrec(512)
		lc.Mul(lo, new(big.Float).SetPrec(512).Mul(lo, lo))
		hc.Mul(hi, new(big.Float).SetPrec(512).Mul(hi, hi))
		bx := new(big.Float).SetPrec(512).SetFloat64(x)
		if bx.Cmp(lc) < 0 || bx.Cmp(hc) > 0 {
			t.Fatalf("libmCbrt(%x) = %x is not correctly rounded", x, y)
		}
	}
	for _, v := range []float64{0, 1, 8, 27, 0.125, -64, 0x1p-1074} {
		if got, want := cube(libmCbrt(v)), new(big.Float).SetPrec(512).SetFloat64(v); v != 0x1p-1074 && got.Cmp(want) != 0 {
			t.Errorf("libmCbrt(%v)^3 = %v", v, got)
		}
	}
}

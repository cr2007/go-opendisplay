package icc

import (
	"bytes"
	"encoding/binary"
	"math"
)

// The test profiles are built here, so no profile file of unclear license
// enters the repository. testdata/*.icc holds the same bytes for the oracle.

type profileSpec struct {
	name  string        // file name in testdata
	desc  string        // profile description
	v4    bool          // a version 4 header and an mluc description
	prim  [3][2]float64 // chromaticity of red, green and blue
	white [3]float64    // XYZ of the device white
	trc   []byte        // curv or para tag data, used for all three channels
	extra []tag         // more tags, for example a LUT
	pad   int           // size of a filler tag, to make a long profile
}

type tag struct {
	sig  string
	data []byte
}

var (
	d50 = [3]float64{0.9642, 1, 0.8249}
	d65 = xy(0.3127, 0.3290)

	srgbCurve = paraTag(3, 2.4, 1/1.055, 0.055/1.055, 1/12.92, 0.04045)

	specs = []profileSpec{
		{
			name: "displayp3", desc: "Test Display P3", v4: true, white: d65, trc: srgbCurve,
			prim: [3][2]float64{{0.680, 0.320}, {0.265, 0.690}, {0.150, 0.060}},
		},
		{
			name: "adobergb", desc: "Test Adobe RGB (1998)", white: d65, trc: curvGamma(563.0 / 256),
			prim: [3][2]float64{{0.640, 0.330}, {0.210, 0.710}, {0.150, 0.060}},
		},
		{
			name: "prophoto", desc: "Test ProPhoto RGB", white: d50, trc: curvGamma(461.0 / 256),
			prim: [3][2]float64{{0.7347, 0.2653}, {0.1596, 0.8404}, {0.0366, 0.0001}},
		},
		{
			name: "rec2020", desc: "Test Rec. 2020 table", v4: true, white: d65,
			trc:  curvTable(1024, func(x float64) float64 { return math.Pow(x, 2.4) }),
			prim: [3][2]float64{{0.708, 0.292}, {0.170, 0.797}, {0.131, 0.046}},
		},
	}

	srgbSpec = profileSpec{
		name: "srgb-geometry", desc: "Test colours", white: d65, trc: srgbCurve,
		prim: [3][2]float64{{0.640, 0.330}, {0.300, 0.600}, {0.150, 0.060}},
	}
)

func xy(x, y float64) [3]float64 { return [3]float64{x / y, 1, (1 - x - y) / y} }

// colorants returns the PCS (D50) colorant matrix of a device: the columns
// are rXYZ, gXYZ and bXYZ. Bradford adapts the device white to D50.
func colorants(prim [3][2]float64, white [3]float64) [9]float64 {
	var cols [9]float64
	for c, p := range prim {
		v := xy(p[0], p[1])
		for r := range 3 {
			cols[r*3+c] = v[r]
		}
	}
	s := apply(invert3(cols), white)
	for r := range 3 {
		for c := range 3 {
			cols[r*3+c] *= s[c]
		}
	}
	bradford := [9]float64{0.8951, 0.2664, -0.1614, -0.7502, 1.7135, 0.0367, 0.0389, -0.0685, 1.0296}
	ls, ld := apply(bradford, white), apply(bradford, d50)
	scale := [9]float64{ld[0] / ls[0], 0, 0, 0, ld[1] / ls[1], 0, 0, 0, ld[2] / ls[2]}
	return mul3(invert3(bradford), mul3(scale, mul3(bradford, cols)))
}

func apply(m [9]float64, v [3]float64) (o [3]float64) {
	for i := range 3 {
		o[i] = m[3*i]*v[0] + m[3*i+1]*v[1] + m[3*i+2]*v[2]
	}
	return
}

func s15(v float64) []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(int32(math.Round(v*65536))))
}

func xyzTag(v [3]float64) []byte {
	return append([]byte("XYZ \x00\x00\x00\x00"), append(s15(v[0]), append(s15(v[1]), s15(v[2])...)...)...)
}

func curvGamma(g float64) []byte {
	b := binary.BigEndian.AppendUint32([]byte("curv\x00\x00\x00\x00"), 1)
	return binary.BigEndian.AppendUint16(b, uint16(math.Round(g*256)))
}

func curvTable(n int, f func(float64) float64) []byte {
	b := binary.BigEndian.AppendUint32([]byte("curv\x00\x00\x00\x00"), uint32(n))
	for i := range n {
		b = binary.BigEndian.AppendUint16(b, uint16(math.Round(f(float64(i)/float64(n-1))*65535)))
	}
	return b
}

func paraTag(kind uint16, params ...float64) []byte {
	b := binary.BigEndian.AppendUint16([]byte("para\x00\x00\x00\x00"), kind)
	b = append(b, 0, 0)
	for _, p := range params {
		b = append(b, s15(p)...)
	}
	return b
}

// descTag makes a v2 textDescription or a v4 mluc description.
func descTag(s string, v4 bool) []byte {
	if !v4 {
		b := binary.BigEndian.AppendUint32([]byte("desc\x00\x00\x00\x00"), uint32(len(s)+1))
		b = append(append(b, s...), 0)
		return append(b, make([]byte, 4+4+2+1+67)...) // empty Unicode and ScriptCode parts
	}
	var u []byte
	for _, r := range s {
		u = binary.BigEndian.AppendUint16(u, uint16(r))
	}
	b := binary.BigEndian.AppendUint32([]byte("mluc\x00\x00\x00\x00"), 1)
	b = binary.BigEndian.AppendUint32(b, 12)
	b = append(b, "enUS"...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(u)))
	b = binary.BigEndian.AppendUint32(b, 28)
	return append(b, u...)
}

func (s profileSpec) build() []byte {
	m := colorants(s.prim, s.white)
	tags := []tag{
		{"desc", descTag(s.desc, s.v4)},
		{"wtpt", xyzTag(d50)},
		{"rXYZ", xyzTag([3]float64{m[0], m[3], m[6]})},
		{"gXYZ", xyzTag([3]float64{m[1], m[4], m[7]})},
		{"bXYZ", xyzTag([3]float64{m[2], m[5], m[8]})},
		{"rTRC", s.trc}, {"gTRC", s.trc}, {"bTRC", s.trc},
	}
	tags = append(tags, s.extra...)
	if s.pad > 0 {
		tags = append(tags, tag{"pad0", append([]byte("data\x00\x00\x00\x00"), make([]byte, s.pad)...)})
	}
	return assemble(tags, s.v4)
}

func assemble(tags []tag, v4 bool) []byte {
	dir := binary.BigEndian.AppendUint32(nil, uint32(len(tags)))
	var body []byte
	start := 128 + 4 + 12*len(tags)
	for _, t := range tags {
		dir = append(dir, t.sig...)
		dir = binary.BigEndian.AppendUint32(dir, uint32(start+len(body)))
		dir = binary.BigEndian.AppendUint32(dir, uint32(len(t.data)))
		body = append(append(body, t.data...), make([]byte, -len(t.data)&3)...)
	}
	h := make([]byte, 128)
	binary.BigEndian.PutUint32(h, uint32(128+len(dir)+len(body)))
	h[8] = 2
	if v4 {
		h[8], h[9] = 4, 0x30
	}
	copy(h[12:], "mntrRGB XYZ ")
	binary.BigEndian.PutUint16(h[24:], 2026)
	binary.BigEndian.PutUint16(h[26:], 1)
	binary.BigEndian.PutUint16(h[28:], 1)
	copy(h[36:], "acsp")
	copy(h[68:], bytes.Join([][]byte{s15(d50[0]), s15(d50[1]), s15(d50[2])}, nil))
	return append(append(h, dir...), body...)
}

// det2 and invert3 serve only the tests (moved from icc.go, unchanged).
func det2(a, b, c, d float64) float64 { return float64(a*d) - float64(b*c) }

func invert3(m [9]float64) [9]float64 {
	c := [9]float64{ // cofactors
		det2(m[4], m[5], m[7], m[8]), -det2(m[3], m[5], m[6], m[8]), det2(m[3], m[4], m[6], m[7]),
		-det2(m[1], m[2], m[7], m[8]), det2(m[0], m[2], m[6], m[8]), -det2(m[0], m[1], m[6], m[7]),
		det2(m[1], m[2], m[4], m[5]), -det2(m[0], m[2], m[3], m[5]), det2(m[0], m[1], m[3], m[4]),
	}
	det := float64(m[0]*c[0]) + float64(m[1]*c[1]) + float64(m[2]*c[2])
	var out [9]float64
	for i := range 3 {
		for j := range 3 {
			out[3*i+j] = c[3*j+i] / det
		}
	}
	return out
}

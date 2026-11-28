// Package icc converts 8-bit RGB pixels from an embedded ICC profile to sRGB.
//
// Extract reads the profile of a PNG (iCCP) or JPEG (APP2) file. Parse reads
// an RGB matrix and tone curve profile, the kind that Display P3, Adobe RGB
// and ProPhoto use. A profile with a lookup table, a colour space other than
// RGB or a broken structure gives ErrUnsupported. The caller then keeps the
// pixels as they are.
//
// The result matches LittleCMS to one code value. See testdata/README.md.
package icc

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"slices"

	"github.com/cr2007/go-opendisplay/internal/par"
)

// ErrUnsupported marks a profile that this package does not convert.
var ErrUnsupported = errors.New("unsupported ICC profile")

func unsupported(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsupported, fmt.Sprintf(format, a...))
}

// maxProfile bounds the inflated size of a PNG profile.
const maxProfile = 16 << 20

var be = binary.BigEndian

// Extract returns the ICC profile of a PNG or JPEG file. It returns nil and no
// error when the file has no profile or has another format.
func Extract(file []byte) ([]byte, error) {
	switch {
	case bytes.HasPrefix(file, []byte("\x89PNG\r\n\x1a\n")):
		return fromPNG(file[8:])
	case bytes.HasPrefix(file, []byte{0xFF, 0xD8}):
		return fromJPEG(file[2:])
	}
	return nil, nil
}

// fromPNG reads the iCCP chunk: a name, a NUL, a method byte (0) and a zlib
// stream. The chunk comes before the first IDAT.
func fromPNG(b []byte) ([]byte, error) {
	for len(b) >= 12 {
		n, typ := uint64(be.Uint32(b)), string(b[4:8])
		if typ == "IDAT" || typ == "IEND" { // before the length check: the caller may pass only the head
			return nil, nil
		}
		if n > uint64(len(b)-12) {
			return nil, errors.New("PNG chunk is cut")
		}
		if typ != "iCCP" {
			b = b[12+n:]
			continue
		}
		data := b[8 : 8+n]
		i := bytes.IndexByte(data, 0)
		if i < 1 || i+2 > len(data) || data[i+1] != 0 {
			return nil, errors.New("PNG iCCP chunk is malformed")
		}
		zr, err := zlib.NewReader(bytes.NewReader(data[i+2:]))
		if err != nil {
			return nil, fmt.Errorf("PNG iCCP chunk: %w", err)
		}
		p, err := io.ReadAll(io.LimitReader(zr, maxProfile+1))
		if err != nil || len(p) > maxProfile {
			return nil, errors.New("PNG iCCP chunk does not inflate to a profile")
		}
		return p, nil
	}
	return nil, nil
}

// fromJPEG joins the APP2 "ICC_PROFILE" segments by their sequence number.
func fromJPEG(b []byte) ([]byte, error) {
	var parts [][]byte
	for len(b) >= 2 && b[0] == 0xFF {
		m := b[1]
		switch {
		case m == 0xFF: // fill byte
			b = b[1:]
			continue
		case m == 0xDA || m == 0xD9: // scan or end of image
			b = nil
			continue
		case m == 0x01 || (m >= 0xD0 && m <= 0xD8): // no length
			b = b[2:]
			continue
		}
		if len(b) < 4 {
			return nil, errors.New("JPEG segment is cut")
		}
		n := int(be.Uint16(b[2:]))
		if n < 2 || len(b) < 2+n {
			return nil, errors.New("JPEG segment is cut")
		}
		seg := b[4 : 2+n]
		b = b[2+n:]
		if m != 0xE2 || len(seg) < 14 || string(seg[:12]) != "ICC_PROFILE\x00" {
			continue
		}
		seq, total := int(seg[12]), int(seg[13])
		if parts == nil {
			parts = make([][]byte, total)
		}
		if total != len(parts) || seq < 1 || seq > total || parts[seq-1] != nil {
			return nil, errors.New("JPEG ICC segments do not agree")
		}
		parts[seq-1] = seg[14:]
	}
	if parts == nil {
		return nil, nil
	}
	if slices.ContainsFunc(parts, func(p []byte) bool { return p == nil }) {
		return nil, errors.New("JPEG ICC profile has a missing segment")
	}
	return slices.Concat(parts...), nil
}

// Profile is an RGB matrix and tone curve profile, ready to convert to sRGB.
type Profile struct {
	srgb bool
	trc  [3][256]float64 // linear light of each 8-bit code
	m    [9]float64      // linear device RGB to linear sRGB, row major
}

// Parse reads the colorants and tone curves of an RGB matrix profile.
func Parse(b []byte) (*Profile, error) {
	if len(b) < 132 || string(b[36:40]) != "acsp" {
		return nil, unsupported("not a profile")
	}
	if space, pcs := string(b[16:20]), string(b[20:24]); space != "RGB " || pcs != "XYZ " {
		return nil, unsupported("colour space %q with PCS %q", space, pcs)
	}
	n := uint64(be.Uint32(b[128:]))
	if n > uint64(len(b)-132)/12 {
		return nil, unsupported("tag table is cut")
	}
	tags := make(map[string][]byte, n)
	for i := range n {
		e := b[132+12*i:]
		off, size := uint64(be.Uint32(e[4:])), uint64(be.Uint32(e[8:]))
		if off+size > uint64(len(b)) {
			return nil, unsupported("tag %q is out of range", e[:4])
		}
		tags[string(e[:4])] = b[off : off+size]
	}
	for _, s := range []string{"A2B0", "A2B1", "D2B0", "D2B1"} {
		if _, ok := tags[s]; ok {
			return nil, unsupported("lookup table profile")
		}
	}
	var colorants [9]float64 // the columns are rXYZ, gXYZ and bXYZ
	for c, s := range []string{"rXYZ", "gXYZ", "bXYZ"} {
		t := tags[s]
		if len(t) < 20 || string(t[:4]) != "XYZ " {
			return nil, unsupported("no %s tag", s)
		}
		for r := range 3 {
			colorants[3*r+c] = float64(int32(be.Uint32(t[8+4*r:]))) / 65536
		}
	}
	p := &Profile{srgb: describesSRGB(tags["desc"]), m: mul3(xyzToSRGB, colorants)}
	for c, s := range []string{"rTRC", "gTRC", "bTRC"} {
		trc, err := curve(tags[s])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s, err)
		}
		p.trc[c] = *trc
	}
	return p, nil
}

// IsSRGB reports whether the profile description names sRGB. The caller
// should skip the conversion then, as py-opendisplay does.
func (p *Profile) IsSRGB() bool { return p.srgb }

// describesSRGB is the test of py-opendisplay: the description holds "srgb",
// in any case. Dropping the NUL bytes reads both a v2 desc (ASCII) and a v4
// mluc (UTF-16) text.
//
// shortcut: the name decides, not the colorants. A wide gamut profile with
// "sRGB" in its name is skipped, as in py-opendisplay.
func describesSRGB(desc []byte) bool {
	if len(desc) < 8 {
		return false
	}
	return bytes.Contains(bytes.ToLower(bytes.ReplaceAll(desc[8:], []byte{0}, nil)), []byte("srgb"))
}

// curve evaluates a curv or para tag at the 256 values of an 8-bit channel.
// ICC.1:2022 describes both in 10.6 and 10.18.
func curve(t []byte) (*[256]float64, error) {
	if len(t) < 12 {
		return nil, unsupported("short curve")
	}
	var f func(x float64) float64
	switch string(t[:4]) {
	case "curv":
		switch n := uint64(be.Uint32(t[8:])); {
		case n == 0:
			f = func(x float64) float64 { return x }
		case n == 1 && len(t) >= 14:
			g := float64(be.Uint16(t[12:])) / 256
			f = func(x float64) float64 { return math.Pow(x, g) }
		case n > 1 && n <= uint64(len(t)-12)/2:
			// LittleCMS interpolates a table with 16-bit integers (cmsintrp.c,
			// LinLerp1D). This does the same, so that the codes match it.
			f = func(x float64) float64 {
				pos := int(math.Round(x*65535)) * int(n-1)
				pos += (pos + 0x7fff) / 0xffff
				i, rest := pos>>16, pos&0xffff
				y := int(be.Uint16(t[12+2*i:]))
				if rest != 0 {
					y += ((int(be.Uint16(t[14+2*i:]))-y)*rest + 0x8000) >> 16
				}
				return float64(y) / 65535
			}
		default:
			return nil, unsupported("short curve")
		}
	case "para":
		kind := be.Uint16(t[8:])
		if kind > 4 || len(t) < 12+4*[...]int{1, 3, 4, 5, 7}[kind] {
			return nil, unsupported("bad parametric curve")
		}
		var q [7]float64
		for i := range [...]int{1, 3, 4, 5, 7}[kind] {
			q[i] = float64(int32(be.Uint32(t[12+4*i:]))) / 65536
		}
		// Every kind is the 7 parameter form: y = (ax+b)^g + e above d, else cx+f.
		g, a, b := q[0], q[1], q[2]
		c, d, e, ff := 0.0, -b/a, 0.0, 0.0
		switch kind {
		case 0:
			a, b, d = 1, 0, 0
		case 2:
			e, ff = q[3], q[3]
		case 3:
			c, d = q[3], q[4]
		case 4:
			c, d, e, ff = q[3], q[4], q[5], q[6]
		}
		f = func(x float64) float64 {
			if x >= d {
				return math.Pow(max(float64(a*x)+b, 0), g) + e
			}
			return float64(c*x) + ff
		}
	default:
		return nil, unsupported("curve type %q", t[:4])
	}
	var out [256]float64
	for i := range out {
		out[i] = min(max(f(float64(i)/255), 0), 1)
	}
	return &out, nil
}

// xyzToSRGB maps PCS XYZ (D50) to linear sRGB. It is the inverse of the
// colorants of the LittleCMS sRGB profile: Rec. 709 primaries, D65 white at
// x 0.3127 y 0.3290, Bradford adaptation to D50. LittleCMS keeps them as
// doubles in memory. The s15Fixed16 values in a saved profile are not the
// same, and they change the code of 0.5% of the pixels. TestSRGBMatrix
// derives the numbers.
var xyzToSRGB = [9]float64{
	3.1341863642368195, -1.6172089589982743, -0.49069406400638382,
	-0.97874850419069392, 1.9161300967735859, 0.033433399159995547,
	0.071963927802246752, -0.22899387345320316, 1.4057537328964433,
}

// codeAbove[k] is the linear light above which the sRGB code is more than k.
// A search in it rounds, clips and encodes in one step, without a pow call.
var codeAbove = func() (t [255]float64) {
	for k := range t {
		y := (float64(k) + 0.5) / 255
		if y <= 0.04045 {
			t[k] = y / 12.92
		} else {
			t[k] = math.Pow((y+0.055)/1.055, 2.4)
		}
	}
	return
}()

// ToSRGB converts img in place from the profile to sRGB. Alpha stays as it is.
func (p *Profile) ToSRGB(img *image.RGBA) {
	r := img.Rect
	par.For(r.Dy(), func(lo, hi int) {
		for y := r.Min.Y + lo; y < r.Min.Y+hi; y++ {
			row := img.Pix[img.PixOffset(r.Min.X, y):][:4*r.Dx()]
			for i := 0; i < len(row); i += 4 {
				lr, lg, lb := p.trc[0][row[i]], p.trc[1][row[i+1]], p.trc[2][row[i+2]]
				for c := range 3 {
					l := float64(p.m[3*c]*lr) + float64(p.m[3*c+1]*lg) + float64(p.m[3*c+2]*lb)
					code, _ := slices.BinarySearch(codeAbove[:], l)
					row[i+c] = uint8(code)
				}
			}
		}
	})
}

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

func mul3(a, b [9]float64) (o [9]float64) {
	for i := range 3 {
		for j := range 3 {
			o[3*i+j] = float64(a[3*i]*b[j]) + float64(a[3*i+1]*b[3+j]) + float64(a[3*i+2]*b[6+j])
		}
	}
	return
}

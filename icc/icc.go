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
	"runtime"
	"slices"

	"github.com/cr2007/go-opendisplay/internal/par"
)

// ErrUnsupported marks a profile that this package does not convert.
var ErrUnsupported = errors.New("unsupported ICC profile")

// unsupported gives an error that wraps [ErrUnsupported], with the formatted text.
func unsupported(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsupported, fmt.Sprintf(format, a...))
}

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

// fromPNG gives the inflated profile of the iCCP chunk in the PNG chunks b, or
// nil when no iCCP chunk comes before the pixel data.
func fromPNG(b []byte) ([]byte, error) {
	// Step 1: find the iCCP chunk before IDAT.
	for len(b) >= 12 {
		n, typ := uint64(be.Uint32(b)), string(b[4:8])
		if typ == "IDAT" || typ == "IEND" {
			return nil, nil
		}
		if n > uint64(len(b)-12) {
			return nil, errors.New("PNG chunk is cut")
		}
		if typ != "iCCP" {
			b = b[12+n:]
			continue
		}
		// Step 2: check the header and inflate the profile.
		data := b[8 : 8+n]
		i := bytes.IndexByte(data, 0)
		malformed := i < 1 || i+2 > len(data) || data[i+1] != 0
		if malformed {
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

// fromJPEG joins the ICC_PROFILE APP2 segments in the JPEG segments b by their
// sequence numbers, or gives nil when there are none.
func fromJPEG(b []byte) ([]byte, error) {
	// Step 1: walk the markers up to the scan.
	var parts [][]byte
	for len(b) >= 2 && b[0] == 0xFF {
		m := b[1]
		switch {
		case m == 0xFF:
			b = b[1:]
			continue
		case m == 0xDA || m == 0xD9:
			b = nil
			continue
		case m == 0x01 || (m >= 0xD0 && m <= 0xD8):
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
		// Step 1.1: keep each ICC_PROFILE segment by number.
		seg := b[4 : 2+n]
		b = b[2+n:]
		notICCSegment := m != 0xE2 || len(seg) < 14 || string(seg[:12]) != "ICC_PROFILE\x00"
		if notICCSegment {
			continue
		}
		seq, total := int(seg[12]), int(seg[13])
		if parts == nil {
			parts = make([][]byte, total)
		}
		segmentsDisagree := total != len(parts) || seq < 1 || seq > total || parts[seq-1] != nil
		if segmentsDisagree {
			return nil, errors.New("JPEG ICC segments do not agree")
		}
		parts[seq-1] = seg[14:]
	}
	// Step 2: join the segments.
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
	trc  [3][256]float64
	m    [9]float64
}

var usedTags = map[string]bool{
	"A2B0": true, "A2B1": true, "D2B0": true, "D2B1": true, "desc": true,
	"rXYZ": true, "gXYZ": true, "bXYZ": true, "rTRC": true, "gTRC": true, "bTRC": true,
}

// readTags returns the data of the tags in usedTags, after it checks every tag of
// the table.
func readTags(b []byte) (map[string][]byte, error) {
	n := uint64(be.Uint32(b[128:]))
	if n > uint64(len(b)-132)/12 {
		return nil, unsupported("tag table is cut")
	}
	tags := make(map[string][]byte, len(usedTags))
	for i := range n {
		e := b[132+12*i:]
		off, size := uint64(be.Uint32(e[4:])), uint64(be.Uint32(e[8:]))
		if off+size > uint64(len(b)) {
			return nil, unsupported("tag %q is out of range", e[:4])
		}
		if usedTags[string(e[:4])] {
			tags[string(e[:4])] = b[off : off+size]
		}
	}
	return tags, nil
}

// Parse reads the colorants and tone curves of an RGB matrix profile.
func Parse(b []byte) (*Profile, error) {
	// Step 1: accept only an RGB matrix profile.
	if len(b) < 132 || string(b[36:40]) != "acsp" {
		return nil, unsupported("not a profile")
	}
	if space, pcs := string(b[16:20]), string(b[20:24]); space != "RGB " || pcs != "XYZ " {
		return nil, unsupported("colour space %q with PCS %q", space, pcs)
	}
	tags, err := readTags(b)
	if err != nil {
		return nil, err
	}
	for _, s := range []string{"A2B0", "A2B1", "D2B0", "D2B1"} {
		if _, ok := tags[s]; ok {
			return nil, unsupported("lookup table profile")
		}
	}
	// Step 2: read the colorants.
	var colorants [9]float64
	for c, s := range []string{"rXYZ", "gXYZ", "bXYZ"} {
		t := tags[s]
		if len(t) < 20 || string(t[:4]) != "XYZ " {
			return nil, unsupported("no %s tag", s)
		}
		for r := range 3 {
			colorants[3*r+c] = float64(int32(be.Uint32(t[8+4*r:]))) / 65536
		}
	}
	// Step 3: read the tone curves.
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

// describesSRGB reports whether the desc tag holds "srgb", in any case.
func describesSRGB(desc []byte) bool {
	if len(desc) < 8 {
		return false
	}
	return bytes.Contains(bytes.ToLower(bytes.ReplaceAll(desc[8:], []byte{0}, nil)), []byte("srgb"))
}

// curve gives the 256 values of the curv or para tag t, clamped to 0..1.
func curve(t []byte) (*[256]float64, error) {
	if len(t) < 12 {
		return nil, unsupported("short curve")
	}
	// Step 1: make the function of the curve type.
	var f func(x float64) float64
	switch string(t[:4]) {
	// Step 1.1: identity, gamma or table.
	case "curv":
		switch n := uint64(be.Uint32(t[8:])); {
		case n == 0:
			f = func(x float64) float64 { return x }
		case n == 1 && len(t) >= 14:
			g := float64(be.Uint16(t[12:])) / 256
			f = func(x float64) float64 { return math.Pow(x, g) }
		case n > 1 && n <= uint64(len(t)-12)/2:
			f = func(x float64) float64 {
				pos := int64(math.Round(x*65535)) * int64(n-1)
				pos += (pos + 0x7fff) / 0xffff
				i, rest := int(pos>>16), pos&0xffff
				y := int64(be.Uint16(t[12+2*i:]))
				if rest != 0 {
					y += ((int64(be.Uint16(t[14+2*i:]))-y)*rest + 0x8000) >> 16
				}
				return float64(y) / 65535
			}
		default:
			return nil, unsupported("short curve")
		}
	// Step 1.2: parametric curve.
	case "para":
		kind := be.Uint16(t[8:])
		if kind > 4 || len(t) < 12+4*[...]int{1, 3, 4, 5, 7}[kind] {
			return nil, unsupported("bad parametric curve")
		}
		var q [7]float64
		for i := range [...]int{1, 3, 4, 5, 7}[kind] {
			q[i] = float64(int32(be.Uint32(t[12+4*i:]))) / 65536
		}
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
	// Step 2: sample 256 points and clamp.
	var out [256]float64
	for i := range out {
		out[i] = min(max(f(float64(i)/255), 0), 1)
	}
	return &out, nil
}

var xyzToSRGB = [9]float64{
	3.1341863642368195, -1.6172089589982743, -0.49069406400638382,
	-0.97874850419069392, 1.9161300967735859, 0.033433399159995547,
	0.071963927802246752, -0.22899387345320316, 1.4057537328964433,
}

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
	par.For(r.Dy(), runtime.GOMAXPROCS(0), func(lo, hi int) {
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

// mul3 gives the product a*b of two row-major 3x3 matrices.
func mul3(a, b [9]float64) (o [9]float64) {
	for i := range 3 {
		for j := range 3 {
			o[3*i+j] = float64(a[3*i]*b[j]) + float64(a[3*i+1]*b[3+j]) + float64(a[3*i+2]*b[6+j])
		}
	}
	return
}

package icc

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"runtime"
	"slices"
	"testing"
)

func mustParse(t *testing.T, b []byte) *Profile {
	t.Helper()
	p, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// pixel gives the pixel r, g, b with alpha 200 after a conversion with p.
func pixel(p *Profile, r, g, b uint8) [4]uint8 {
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	copy(img.Pix, []uint8{r, g, b, 200})
	p.ToSRGB(img)
	return [4]uint8(img.Pix)
}

func TestAdobeRGBKnownValue(t *testing.T) {
	got := pixel(mustParse(t, specs[1].build()), 120, 160, 100)
	if got != [4]uint8{99, 161, 96, 200} {
		t.Fatalf("got %v, want [99 161 96 200] (alpha stays)", got)
	}
}

func TestSRGBGeometryIsIdentity(t *testing.T) {
	p := mustParse(t, srgbSpec.build())
	for v := range 256 {
		for _, c := range [][3]int{{v, v, v}, {v, 0, 255 - v}, {255, v, 0}, {v, 255, v}} {
			got := pixel(p, uint8(c[0]), uint8(c[1]), uint8(c[2]))
			for i := range 3 {
				if d := int(got[i]) - c[i]; d < -1 || d > 1 {
					t.Fatalf("%v became %v", c, got)
				}
			}
		}
	}
}

func TestSRGBMatrix(t *testing.T) {
	want := invert3(colorants(srgbSpec.prim, srgbSpec.white))
	for i, w := range want {
		if d := xyzToSRGB[i] - w; d < -1e-12 || d > 1e-12 {
			t.Errorf("xyzToSRGB[%d] = %.17g, derived %.17g", i, xyzToSRGB[i], w)
		}
	}
}

func TestIsSRGB(t *testing.T) {
	for _, c := range []struct {
		desc string
		v4   bool
		want bool
	}{
		{"sRGB IEC61966-2.1", false, true},
		{"SRGB built-in", true, true},
		{"Display P3", true, false},
		{"Adobe RGB (1998)", false, false},
	} {
		s := srgbSpec
		s.desc, s.v4 = c.desc, c.v4
		if got := mustParse(t, s.build()).IsSRGB(); got != c.want {
			t.Errorf("%q: IsSRGB %v, want %v", c.desc, got, c.want)
		}
	}
}

// patched gives a copy of b with s at offset off.
func patched(b []byte, off int, s string) []byte {
	b = slices.Clone(b)
	copy(b[off:], s)
	return b
}

func TestParseUnsupported(t *testing.T) {
	good := srgbSpec.build()
	lut := srgbSpec
	lut.extra = []tag{{"A2B0", []byte("mft2\x00\x00\x00\x00")}}
	shortCurve := srgbSpec
	shortCurve.trc = srgbCurve[:20]
	badOffset := slices.Clone(good)
	binary.BigEndian.PutUint32(badOffset[132+4:], 1<<30)
	cases := map[string][]byte{
		"LUT":              lut.build(),
		"missing tag":      patched(good, bytes.Index(good, []byte("gTRC")), "xTRC"),
		"short curve":      shortCurve.build(),
		"CMYK":             patched(good, 16, "CMYK"),
		"Lab PCS":          patched(good, 20, "Lab "),
		"no signature":     patched(good, 36, "xxxx"),
		"short header":     good[:100],
		"short tag list":   good[:140],
		"tag out of range": badOffset,
		"cut data":         good[:len(good)-20],
		"empty":            nil,
	}
	for name, b := range cases {
		if _, err := Parse(b); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: got %v, want ErrUnsupported", name, err)
		}
	}
}

func TestCurve(t *testing.T) {
	for name, c := range map[string]struct {
		tag  []byte
		want [3]float64
	}{
		"curv identity": {[]byte("curv\x00\x00\x00\x00\x00\x00\x00\x00"), [3]float64{0, 0.2, 1}},
		"curv gamma 2":  {curvGamma(2), [3]float64{0, 0.04, 1}},
		"curv table":    {append([]byte("curv\x00\x00\x00\x00\x00\x00\x00\x03"), 0, 0, 0x40, 0, 0xFF, 0xFF), [3]float64{0, 0.2 * 2 * 0x4000 / 65535.0, 1}},
		"para 0":        {paraTag(0, 2), [3]float64{0, 0.04, 1}},
		"para clamped":  {paraTag(2, 1, 2, 0, -0.5), [3]float64{0, 0, 1}},
		"para 1":        {paraTag(1, 1, 1, -0.25), [3]float64{0, 0, 0.75}},
		"para 2":        {paraTag(2, 1, 1, -0.25, 0.1), [3]float64{0.1, 0.1, 0.85}},
		"para 3":        {paraTag(3, 1, 1, -0.25, 0.5, 0.25), [3]float64{0, 0.1, 0.75}},
		"para 4":        {paraTag(4, 1, 1, -0.25, 0.5, 0.25, 0.1, 0.2), [3]float64{0.2, 0.3, 0.85}},
	} {
		got, err := curve(c.tag)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for i, code := range []int{0, 51, 255} {
			if d := got[code] - c.want[i]; d < -1e-4 || d > 1e-4 {
				t.Errorf("%s: code %d gives %.5f, want %.5f", name, code, got[code], c.want[i])
			}
		}
	}
}

// chunk gives a PNG chunk of type typ with its CRC.
func chunk(typ string, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	b = append(append(b, typ...), data...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

// iccpChunk gives a PNG iCCP chunk that holds profile.
func iccpChunk(profile []byte) []byte {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(profile)
	w.Close()
	return chunk("iCCP", append([]byte("test\x00\x00"), z.Bytes()...))
}

func testImage() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range 64 {
		img.SetRGBA(i%8, i/8, color.RGBA{uint8(i * 4), uint8(255 - i*4), 99, 255})
	}
	return img
}

// pngWith gives a PNG file with chunks after the IHDR chunk.
func pngWith(t *testing.T, chunks ...[]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, testImage()); err != nil {
		t.Fatal(err)
	}
	f := b.Bytes()
	const afterIHDR = 8 + 25
	out := slices.Concat(f[:afterIHDR], slices.Concat(chunks...), f[afterIHDR:])
	if _, err := png.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("test PNG does not decode: %v", err)
	}
	return out
}

// app2 gives a JPEG APP2 segment with part seq of total of an ICC profile.
func app2(seq, total int, part []byte) []byte {
	b := []byte{0xFF, 0xE2}
	b = binary.BigEndian.AppendUint16(b, uint16(2+12+2+len(part)))
	return append(append(b, "ICC_PROFILE\x00"...), append([]byte{byte(seq), byte(total)}, part...)...)
}

// jpegWith gives a JPEG file with segs after the SOI marker.
func jpegWith(t *testing.T, segs ...[]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, testImage(), nil); err != nil {
		t.Fatal(err)
	}
	f := b.Bytes()
	out := slices.Concat(f[:2], slices.Concat(segs...), f[2:])
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("test JPEG does not decode: %v", err)
	}
	return out
}

func TestExtractPNG(t *testing.T) {
	want := specs[0].build()
	got, err := Extract(pngWith(t, chunk("gAMA", []byte{0, 1, 2, 3}), iccpChunk(want)))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %d bytes, err %v; want the %d byte profile", len(got), err, len(want))
	}
}

func TestExtractPNGHeadCutInPixels(t *testing.T) {
	file := pngWith(t, chunk("gAMA", []byte{0, 1, 2, 3}))
	i := bytes.Index(file, []byte("IDAT"))
	if i < 0 {
		t.Fatal("no IDAT in the test PNG")
	}
	if got, err := Extract(file[:i+8]); got != nil || err != nil {
		t.Fatalf("got %d bytes, err %v; want no profile and no error", len(got), err)
	}
}

func TestExtractJPEGThreeSegmentsOutOfOrder(t *testing.T) {
	s := specs[1]
	s.pad = 150000
	want := s.build()
	const n = 65000
	parts := [][]byte{want[:n], want[n : 2*n], want[2*n:]}
	if len(parts[2]) == 0 {
		t.Fatal("profile too short for three segments")
	}
	file := jpegWith(t, app2(2, 3, parts[1]), app2(3, 3, parts[2]), app2(1, 3, parts[0]))
	got, err := Extract(file)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %d bytes, err %v; want the %d byte profile", len(got), err, len(want))
	}
}

func TestExtractNoProfile(t *testing.T) {
	for name, file := range map[string][]byte{
		"png":      pngWith(t),
		"png sRGB": pngWith(t, chunk("sRGB", []byte{0})),
		"jpeg":     jpegWith(t),
		"gif":      []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"),
		"empty":    nil,
	} {
		if got, err := Extract(file); got != nil || err != nil {
			t.Errorf("%s: got %d bytes, err %v; want nil, nil", name, len(got), err)
		}
	}
}

func TestExtractBroken(t *testing.T) {
	p := specs[0].build()
	bad := chunk("iCCP", append([]byte("test\x00\x00"), "not zlib"...))
	noName := chunk("iCCP", []byte{0, 0, 1, 2, 3})
	badMethod := chunk("iCCP", []byte("test\x00\x07xyz"))
	for name, file := range map[string][]byte{
		"png bad zlib":   pngWith(t, bad),
		"png no name":    pngWith(t, noName),
		"png bad method": pngWith(t, badMethod),
		"png cut chunk":  pngWith(t, iccpChunk(p))[:60],
		"jpeg gap":       jpegWith(t, app2(1, 3, p[:100]), app2(3, 3, p[100:])),
		"jpeg duplicate": jpegWith(t, app2(1, 2, p[:100]), app2(1, 2, p[100:])),
		"jpeg bad count": jpegWith(t, app2(1, 2, p[:100]), app2(2, 3, p[100:])),
		"jpeg cut":       jpegWith(t, app2(1, 1, p))[:200],
		"jpeg zero seq":  jpegWith(t, app2(0, 1, p)),
	} {
		if got, err := Extract(file); err == nil {
			t.Errorf("%s: got %d bytes and no error", name, len(got))
		}
	}
}

func TestParseBigCurveTable(t *testing.T) {
	for _, n := range []int{4096, 32770, 70000} {
		s := specs[3]
		s.trc = curvTable(n, func(x float64) float64 { return math.Pow(x, 2.4) })
		p, err := Parse(s.build())
		if err != nil {
			t.Fatalf("%d entries: %v", n, err)
		}
		if got, want := p.trc[0][128], math.Pow(128.0/255, 2.4); math.Abs(got-want) > 1e-3 {
			t.Errorf("%d entries: curve at 128 is %.5f, want %.5f", n, got, want)
		}
	}
}

func TestParseBigTagTableAllocatesLittle(t *testing.T) {
	const n = 1 << 20
	b := make([]byte, 132+12*n)
	copy(b[16:], "RGB XYZ ")
	copy(b[36:], "acsp")
	binary.BigEndian.PutUint32(b[128:], n)
	for i := range n {
		binary.BigEndian.PutUint32(b[132+12*i:], uint32(i))
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Parse(b)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("got %v, want ErrUnsupported", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 1<<20 {
		t.Fatalf("Parse allocated %d bytes for %d tags it does not use; want at most 1 MiB", got, n)
	}
}

func TestCurveTwoEntryTable(t *testing.T) {
	got, err := curve(curvTable(2, func(x float64) float64 { return x }))
	if err != nil {
		t.Fatal(err)
	}
	for c, v := range got {
		if want := float64(c) / 255; math.Abs(v-want) > 1e-4 {
			t.Fatalf("code %d gives %.5f, want %.5f", c, v, want)
		}
	}
}

func TestReadTagsChecksEachTagAndKeepsTheUsedOnes(t *testing.T) {
	s := srgbSpec
	s.extra = []tag{{"zzzz", []byte("data")}}
	b := s.build()
	tags, err := readTags(b)
	if err != nil || tags["rXYZ"] == nil || tags["zzzz"] != nil {
		t.Fatalf("tags %v, %v; want rXYZ and no zzzz", tags, err)
	}
	binary.BigEndian.PutUint32(b[bytes.Index(b, []byte("zzzz"))+4:], 1<<30)
	if _, err := readTags(b); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("an unused tag out of range: %v, want ErrUnsupported", err)
	}
}

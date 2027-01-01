package imaging

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

type golden struct {
	Fit []struct {
		Name, Src           string
		Rotation, Fit, W, H int
	}
	Encoders []struct {
		Func       string
		W, H       int
		Indices    []byte
		Out        []byte
		Codes      []int
		Bwgbry     bool
		Half       bool
		Error      string
		Scheme     int
		EntryCodes []uint16 `json:"entry_codes"`
		Passes     int
	}
	Partial []struct {
		Kind                   string
		W, H                   int
		Indices, Old, New, Out []byte
		Scheme                 int
		Rect, Bbox, Aligned    []int
	}
	Zlib []struct {
		Name       string
		Size       int
		PythonSize int `json:"python_size"`
	}
}

func loadGolden(t testing.TB) *golden {
	t.Helper()
	data, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatal(err)
	}
	return &g
}

func readPNG(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// diffRGB gives the count of pixels whose RGB differs and the first one, or ""
// when got equals want.
func diffRGB(got *image.RGBA, want image.Image) string {
	if got.Rect.Size() != want.Bounds().Size() {
		return fmt.Sprintf("size %v, want %v", got.Rect.Size(), want.Bounds().Size())
	}
	n := 0
	first := ""
	wb := want.Bounds()
	for y := 0; y < wb.Dy(); y++ {
		for x := 0; x < wb.Dx(); x++ {
			r, g, b, _ := want.At(wb.Min.X+x, wb.Min.Y+y).RGBA()
			w := [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
			i := got.PixOffset(got.Rect.Min.X+x, got.Rect.Min.Y+y)
			c := [3]uint8{got.Pix[i], got.Pix[i+1], got.Pix[i+2]}
			if c != w {
				if n == 0 {
					first = fmt.Sprintf("pixel (%d,%d) = %v, want %v", x, y, c, w)
				}
				n++
			}
		}
	}
	if n > 0 {
		return fmt.Sprintf("%d pixels differ; first: %s", n, first)
	}
	return ""
}

func paletted(w, h int, pix []byte) *image.Paletted {
	p := image.NewPaletted(image.Rect(0, 0, w, h), nil)
	copy(p.Pix, pix)
	return p
}

func TestNormalize(t *testing.T) {
	for _, name := range []string{"rgb61x37", "rgba29x45", "rgb7x5", "gray40x40", "rgb160x120"} {
		got := Normalize(readPNG(t, filepath.Join("testdata/src", name+".png")))
		if d := diffRGB(got, readPNG(t, filepath.Join("testdata/norm", name+".png"))); d != "" {
			t.Errorf("%s: %s", name, d)
		}
	}
}

func TestNormalizeKeepsOpaqueRGBA(t *testing.T) {
	opaque := image.NewRGBA(image.Rect(0, 0, 11, 3))
	for i := range opaque.Pix {
		opaque.Pix[i] = 0xff
	}
	if Normalize(opaque) != opaque {
		t.Error("an opaque RGBA image is copied")
	}
	for i := 3; i < len(opaque.Pix); i += 4 {
		opaque.Pix[i] = 0xfe
		if Normalize(opaque) == opaque {
			t.Errorf("an RGBA image with alpha 254 at byte %d is not composited", i)
		}
		opaque.Pix[i] = 0xff
	}
	clear := image.NewRGBA(image.Rect(0, 0, 4, 3))
	if got := Normalize(clear); got == clear || got.Pix[3] != 0xff {
		t.Error("an RGBA image with alpha is not composited into a new image")
	}
	moved := opaque.SubImage(image.Rect(1, 1, 3, 3)).(*image.RGBA)
	if got := Normalize(moved); got == moved || got.Rect.Min != (image.Point{}) {
		t.Error("an RGBA image away from the origin is not moved to it")
	}
}

func TestFit(t *testing.T) {
	g := loadGolden(t)
	norm := map[string]*image.RGBA{}
	pass := 0
	for _, c := range g.Fit {
		n, ok := norm[c.Src]
		if !ok {
			n = Normalize(readPNG(t, filepath.Join("testdata/src", c.Src+".png")))
			norm[c.Src] = n
		}
		rot, err := Rotate(n, Rotation(c.Rotation))
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		got, err := Fit(rot, c.W, c.H, FitMode(c.Fit))
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if d := diffRGB(got, readPNG(t, filepath.Join("testdata/fit", c.Name+".png"))); d != "" {
			t.Errorf("%s: %s", c.Name, d)
			continue
		}
		pass++
	}
	t.Logf("fit: %d of %d cases pass", pass, len(g.Fit))
}

// TestFitOfAPart compares Fit of a part of an image with Fit of a copy of the part.
func TestFitOfAPart(t *testing.T) {
	whole := noiseRGBA(400, 300, 3)
	for _, part := range []image.Rectangle{image.Rect(1, 1, 6, 91), image.Rect(1, 1, 61, 91), image.Rect(50, 20, 390, 290)} {
		img := whole.SubImage(part).(*image.RGBA)
		for mode := FitStretch; mode <= FitCrop; mode++ {
			for _, h := range []int{30, part.Dy()} {
				got, err := Fit(img, part.Dx(), h, mode)
				want, _ := Fit(Normalize(img), part.Dx(), h, mode)
				if err != nil || !bytes.Equal(got.Pix, want.Pix) {
					t.Errorf("fit mode %d of the part %v to %d rows, not as the fit of a copy: %v", mode, part, h, err)
				}
			}
		}
	}
}

func TestFitErrors(t *testing.T) {
	// Step 1: Take images that are not whole. The panic must come back to the caller.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	short := image.NewYCbCr(image.Rect(0, 0, 400, 400), image.YCbCrSubsampleRatio420)
	short.Cr = slices.Clip(short.Cr[:len(short.Cr)-1])
	rgba := image.NewRGBA(image.Rect(0, 0, 400, 300))
	rgba.Pix = rgba.Pix[:len(rgba.Pix)-1]
	for name, f := range map[string]func(){
		"fitAny":     func() { _, _ = fitAny(short, 0, 80, 48, int(FitStretch)) },
		"Fit":        func() { _, _ = Fit(rgba, 80, 48, FitStretch) },
		"Rotate 90":  func() { _, _ = Rotate(rgba, Rotate90) },
		"Rotate 180": func() { _, _ = Rotate(rgba, Rotate180) },
		"Rotate 270": func() { _, _ = Rotate(rgba, Rotate270) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s of an image that is not whole gave no panic", name)
				}
			}()
			f()
		}()
	}
	// Step 2: Take bad arguments.
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	if _, err := Fit(img, 0, 4, FitStretch); err == nil {
		t.Error("Fit accepted width 0")
	}
	if _, err := Fit(img, 4, 4, FitMode(9)); err == nil {
		t.Error("Fit accepted fit mode 9")
	}
	if _, err := Rotate(img, Rotation(45)); err == nil {
		t.Error("Rotate accepted 45 degrees")
	}
}

func TestEncoders(t *testing.T) {
	g := loadGolden(t)
	pass := 0
	for i, c := range g.Encoders {
		p := paletted(c.W, c.H, c.Indices)
		var got []byte
		var err error
		switch c.Func {
		case "1bpp":
			got = Encode1bpp(p)
		case "2bpp":
			var codes *[4]uint8
			if c.Codes != nil {
				codes = &[4]uint8{uint8(c.Codes[0]), uint8(c.Codes[1]), uint8(c.Codes[2]), uint8(c.Codes[3])}
			}
			got = Encode2bpp(p, codes)
		case "4bpp":
			got = Encode4bpp(p, c.Bwgbry, c.Half)
		case "bitplanes":
			var a, b []byte
			a, b, err = EncodeBitplanes(p, ColorScheme(c.Scheme))
			got = append(a, b...)
		case "gray4":
			a, b := EncodeGray4Bitplanes(p, [4]uint8{uint8(c.Codes[0]), uint8(c.Codes[1]), uint8(c.Codes[2]), uint8(c.Codes[3])})
			got = append(a, b...)
		case "image":
			got, err = EncodeImage(p, ColorScheme(c.Scheme))
		case "multipass":
			got, err = EncodeMultipass(p, c.EntryCodes, c.Passes)
		default:
			t.Fatalf("case %d: unknown func %q", i, c.Func)
		}
		if (err != nil) != (c.Error != "") {
			t.Errorf("case %d %s %dx%d: error %v, want %q", i, c.Func, c.W, c.H, err, c.Error)
			continue
		}
		if !bytes.Equal(got, c.Out) {
			t.Errorf("case %d %s %dx%d: got %x, want %x", i, c.Func, c.W, c.H, got, c.Out)
			continue
		}
		pass++
	}
	t.Logf("encoders: %d of %d cases pass", pass, len(g.Encoders))
}

func TestEncoderErrors(t *testing.T) {
	p := paletted(2, 1, []byte{0, 3})
	if _, _, err := EncodeBitplanes(p, SchemeMono); err == nil {
		t.Error("EncodeBitplanes accepted MONO")
	}
	for _, s := range []ColorScheme{SchemeBWR, SchemeBWY, SchemeGray4, ColorScheme(99)} {
		if _, err := EncodeImage(p, s); err == nil {
			t.Errorf("EncodeImage accepted scheme %d", s)
		}
	}
	if _, err := EncodeMultipass(p, []uint16{0, 1, 2}, 1); err == nil {
		t.Error("EncodeMultipass accepted an index outside the palette")
	}
	for _, passes := range []int{0, MaxPasses + 1} {
		if _, err := EncodeMultipass(p, []uint16{0, 1, 2, 3}, passes); err == nil {
			t.Errorf("EncodeMultipass accepted %d passes", passes)
		}
	}
}

func TestPartial(t *testing.T) {
	g := loadGolden(t)
	pass := 0
	for i, c := range g.Partial {
		var got, want []int
		var gotB, wantB []byte
		switch c.Kind {
		case "segment":
			r := image.Rect(c.Rect[0], c.Rect[1], c.Rect[0]+c.Rect[2], c.Rect[1]+c.Rect[3])
			b, err := EncodeSegmentWire(paletted(c.W, c.H, c.Indices), r, ColorScheme(c.Scheme))
			if err != nil {
				t.Errorf("case %d: %v", i, err)
				continue
			}
			gotB, wantB = b, c.Out
		case "bbox":
			bbox, ok := BoundingRect(paletted(c.W, c.H, c.Old), paletted(c.W, c.H, c.New))
			if ok {
				got = []int{bbox.Min.X, bbox.Min.Y, bbox.Max.X, bbox.Max.Y}
				if a, ok := AlignRect(bbox, c.W, 8); ok {
					got = append(got, a.Min.X, a.Min.Y, a.Dx(), a.Dy())
				}
			}
			want = append(append(want, c.Bbox...), c.Aligned...)
		case "state":
			var s PartialState
			if err := s.UnmarshalBinary(c.Out); err != nil {
				t.Errorf("case %d: %v", i, err)
				continue
			}
			gotB, _ = s.MarshalBinary()
			wantB = append([]byte(nil), c.Out[:len(c.Out)-2]...)
			wantB[4] = 1
		}
		if fmt.Sprint(got) != fmt.Sprint(want) || !bytes.Equal(gotB, wantB) {
			t.Errorf("case %d %s scheme %d rect %v: got %v %x, want %v %x", i, c.Kind, c.Scheme, c.Rect, got, gotB, want, wantB)
			continue
		}
		pass++
	}
	t.Logf("partial: %d of %d cases pass", pass, len(g.Partial))
}

func TestPartialState(t *testing.T) {
	old := paletted(16, 2, make([]byte, 32))
	var s PartialState
	if _, res := ComputePartialRegion(old, &s, PartialRegions, SchemeMono); res != PartialFallbackFull {
		t.Errorf("empty state: got %v, want full", res)
	}
	s.Commit(0xDEADBEEF, old)
	if s.Etag != 0xDEADBEEF {
		t.Errorf("etag %x", s.Etag)
	}
	if _, res := ComputePartialRegion(old, &s, PartialRegions, SchemeMono); res != PartialNoChange {
		t.Errorf("same frame: got %v, want no change", res)
	}
	next := paletted(16, 2, make([]byte, 32))
	next.SetColorIndex(9, 1, 1)
	if r, res := ComputePartialRegion(next, &s, PartialRegions, SchemeMono); res != PartialRegion || r != image.Rect(8, 1, 16, 2) {
		t.Errorf("one pixel: got %v %v", r, res)
	}
	if r, res := ComputePartialRegion(next, &s, PartialFullFrame, SchemeMono); res != PartialRegion || r != image.Rect(0, 0, 16, 2) {
		t.Errorf("full frame: got %v %v", r, res)
	}
	if _, res := ComputePartialRegion(next, &s, PartialRegions, SchemeBWRY); res != PartialFallbackFull {
		t.Errorf("BWRY: got %v, want full", res)
	}
	data, _ := s.MarshalBinary()
	var back PartialState
	if err := back.UnmarshalBinary(data); err != nil {
		t.Fatal(err)
	}
	if _, res := ComputePartialRegion(old, &back, PartialRegions, SchemeMono); res != PartialNoChange {
		t.Errorf("after round trip: got %v, want no change", res)
	}
	s.Invalidate()
	if _, res := ComputePartialRegion(old, &s, PartialRegions, SchemeMono); res != PartialFallbackFull {
		t.Errorf("after invalidate: got %v, want full", res)
	}
	for _, bad := range [][]byte{nil, data[:24], append([]byte("XXXX"), data[4:]...), data[:len(data)-1]} {
		if err := back.UnmarshalBinary(bad); err == nil {
			t.Errorf("UnmarshalBinary accepted %x", bad)
		}
	}
	if GenerateEtag() == 0 {
		t.Error("GenerateEtag returned 0")
	}
}

func maxDistance(t *testing.T, z []byte) int {
	t.Helper()
	br := &bitReader{data: z[2:]}
	maxD := 0
	for {
		final := br.bits(1)
		typ := br.bits(2)
		switch typ {
		case 0:
			br.align()
			n := int(br.data[br.pos]) | int(br.data[br.pos+1])<<8
			br.pos += 4 + n
		case 1, 2:
			lit, dist := fixedLit, fixedDist
			if typ == 2 {
				lit, dist = readDynamic(br)
			}
			ld, dd := newDecoder(lit), newDecoder(dist)
			for {
				s := ld.decode(br)
				if s < 256 {
					continue
				}
				if s == 256 {
					break
				}
				br.bits(uint(lenExtra[s-257]))
				dc := dd.decode(br)
				if dc >= len(distBase) {
					t.Fatalf("distance code %d is outside the 9-bit window", dc)
				}
				d := int(distBase[dc]) + br.bits(uint(distExtra[dc]))
				maxD = max(maxD, d)
			}
		default:
			t.Fatal("reserved block type")
		}
		if final == 1 {
			return maxD
		}
	}
}

type bitReader struct {
	data  []byte
	pos   int
	nbits uint
	acc   uint32
}

// bits reads n bits, LSB first, as DEFLATE stores them.
func (r *bitReader) bits(n uint) int {
	for r.nbits < n {
		r.acc |= uint32(r.data[r.pos]) << r.nbits
		r.pos++
		r.nbits += 8
	}
	v := r.acc & (1<<n - 1)
	r.acc >>= n
	r.nbits -= n
	return int(v)
}

func (r *bitReader) align() { r.acc, r.nbits = 0, 0 }

type decoder struct{ codes map[[2]int]int }

// newDecoder makes the canonical Huffman decoder of the code lengths.
func newDecoder(lengths []uint8) decoder {
	d := decoder{map[[2]int]int{}}
	var count [16]int
	for _, l := range lengths {
		count[l]++
	}
	count[0] = 0
	var next [16]int
	code := 0
	for b := 1; b < 16; b++ {
		code = (code + count[b-1]) << 1
		next[b] = code
	}
	for s, l := range lengths {
		if l > 0 {
			d.codes[[2]int{int(l), next[l]}] = s
			next[l]++
		}
	}
	return d
}

func (d decoder) decode(r *bitReader) int {
	code := 0
	for l := 1; l <= 15; l++ {
		code = code<<1 | r.bits(1)
		if s, ok := d.codes[[2]int{l, code}]; ok {
			return s
		}
	}
	panic("bad Huffman code")
}

func readDynamic(r *bitReader) (lit, dist []uint8) {
	hlit, hdist, hclen := r.bits(5)+257, r.bits(5)+1, r.bits(4)+4
	cl := make([]uint8, 19)
	for _, s := range clOrder[:hclen] {
		cl[s] = uint8(r.bits(3))
	}
	cd := newDecoder(cl)
	var lengths []uint8
	for len(lengths) < hlit+hdist {
		switch s := cd.decode(r); s {
		case 16:
			for n := r.bits(2) + 3; n > 0; n-- {
				lengths = append(lengths, lengths[len(lengths)-1])
			}
		case 17:
			lengths = append(lengths, make([]uint8, r.bits(3)+3)...)
		case 18:
			lengths = append(lengths, make([]uint8, r.bits(7)+11)...)
		default:
			lengths = append(lengths, uint8(s))
		}
	}
	return lengths[:hlit], lengths[hlit:]
}

func TestCompress(t *testing.T) {
	g := loadGolden(t)
	write := os.Getenv("WRITE_GO_Z") == "1"
	goTotal, pyTotal := 0, 0
	all := sha256.New()
	for _, c := range g.Zlib {
		raw, err := os.ReadFile(filepath.Join("testdata/zlib", c.Name+".bin"))
		if err != nil {
			t.Fatal(err)
		}
		z := Compress(raw)
		all.Write(z)
		if bits, ok := ZlibWindowBits(z); !ok || bits != FirmwareWindowBits {
			t.Errorf("%s: header window %d bits (ok %v), want %d", c.Name, bits, ok, FirmwareWindowBits)
		}
		zr, err := zlib.NewReader(bytes.NewReader(z))
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		back, err := io.ReadAll(zr)
		if err != nil || !bytes.Equal(back, raw) {
			t.Errorf("%s: round trip failed: %v", c.Name, err)
		}
		if d := maxDistance(t, z); d > 1<<FirmwareWindowBits {
			t.Errorf("%s: match distance %d is larger than the window", c.Name, d)
		}
		if write {
			if err := os.WriteFile(filepath.Join("testdata/zlib", c.Name+".go.z"), z, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("%-20s raw %6d  go %6d  python %6d  ratio %.3f", c.Name, c.Size, len(z), c.PythonSize, float64(len(z))/float64(c.PythonSize))
		goTotal += len(z)
		pyTotal += c.PythonSize
	}
	if got, want := fmt.Sprintf("%x", all.Sum(nil)), "e9c4e4ac9bac215cb3e5cdbc463f8906ca87868a17ae74d15fd05a8be14bed15"; got != want {
		t.Errorf("the streams have the hash %s, want %s: Compress gives other bytes than before", got, want)
	}
	t.Logf("total go %d, python %d, ratio %.3f", goTotal, pyTotal, float64(goTotal)/float64(pyTotal))
}

func TestZlibWindowBits(t *testing.T) {
	for _, c := range []struct {
		in   []byte
		bits int
		ok   bool
	}{
		{[]byte{0x18, 0x95}, 9, true},
		{[]byte{0x78, 0x9C}, 15, true},
		{[]byte{0x78}, 0, false},
		{[]byte{0x79, 0x9C}, 0, false},
	} {
		bits, ok := ZlibWindowBits(c.in)
		wrongAnswer := ok != c.ok || (ok && bits != c.bits)
		if wrongAnswer {
			t.Errorf("%x: got %d %v, want %d %v", c.in, bits, ok, c.bits, c.ok)
		}
	}
}

func TestEncodeFrame(t *testing.T) {
	p := paletted(9, 2, []byte{0, 1, 2, 3, 0, 1, 2, 3, 1, 3, 2, 1, 0, 3, 2, 1, 0, 2})
	codes := [4]uint8{0, 1, 3, 2}
	bw1, bw2, _ := EncodeBitplanes(p, SchemeBWR)
	g0, g1 := EncodeGray4Bitplanes(p, codes)
	mono, _ := EncodeImage(p, SchemeMono)
	for _, c := range []struct {
		scheme ColorScheme
		want   []byte
	}{
		{SchemeBWR, append(bw1, bw2...)},
		{SchemeGray4, append(g0, g1...)},
		{SchemeBWRY, Encode2bpp(p, &codes)},
		{SchemeMono, mono},
	} {
		got, err := EncodeFrame(p, c.scheme, &codes, codes)
		if err != nil || !bytes.Equal(got, c.want) {
			t.Errorf("scheme %d: got %x %v, want %x", c.scheme, got, err, c.want)
		}
	}
}

func TestPartialStateCountTrailer(t *testing.T) {
	var s PartialState
	s.Commit(7, image.NewPaletted(image.Rect(0, 0, 8, 2), color.Palette{color.Black, color.White}))
	s.Partials = 3
	b, err := s.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var r PartialState
	err = r.UnmarshalBinary(b)
	restored := err == nil && r.Partials == 3 && r.Etag == 7
	if !restored {
		t.Fatalf("round trip: %v, %d partials, etag %d", err, r.Partials, r.Etag)
	}
	py := b[:len(b)-8]
	err = r.UnmarshalBinary(py)
	readPython := err == nil && r.Partials == 0 && r.Etag == 7
	if !readPython {
		t.Fatalf("Python bytes: %v, %d partials, etag %d", err, r.Partials, r.Etag)
	}
}

func TestFitRefusesEmptySource(t *testing.T) {
	for _, src := range []image.Rectangle{image.Rect(0, 0, 0, 0), image.Rect(0, 0, 0, 5), image.Rect(0, 0, 5, 0)} {
		for _, mode := range []FitMode{FitStretch, FitContain, FitCover, FitCrop} {
			if _, err := Fit(image.NewRGBA(src), 8, 8, mode); err == nil {
				t.Errorf("Fit of a %v source, mode %v: no error", src, mode)
			}
		}
	}
}

func TestEncodeSegmentWireFrameRelative(t *testing.T) {
	at0 := image.NewPaletted(image.Rect(0, 0, 32, 8), color.Palette{color.White, color.Black})
	for i := range at0.Pix {
		at0.Pix[i] = uint8(i*7%5) & 1
	}
	moved := &image.Paletted{Pix: at0.Pix, Stride: at0.Stride, Rect: image.Rect(8, 8, 40, 16), Palette: at0.Palette}
	r := image.Rect(8, 2, 24, 5)
	want, err := EncodeSegmentWire(at0, r, SchemeMono)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := EncodeSegmentWire(moved, r, SchemeMono); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("frame with origin (8,8): % x, %v; want % x, as at origin (0,0)", got, err, want)
	}
}

func TestPartialStateKeepsACopyAndNeedsAnEtag(t *testing.T) {
	p := paletted(16, 2, make([]byte, 32))
	var s PartialState
	s.Commit(7, p)
	p.SetColorIndex(9, 1, 1)
	if _, res := ComputePartialRegion(p, &s, PartialRegions, SchemeMono); res != PartialRegion {
		t.Errorf("a change after Commit: got %v, want a region: Commit must copy the pixels", res)
	}
	s.Etag = 0
	if _, res := ComputePartialRegion(p, &s, PartialRegions, SchemeMono); res != PartialFallbackFull {
		t.Errorf("etag 0: got %v, want a full frame", res)
	}
}

func TestPartialStateVersion2(t *testing.T) {
	v1 := []byte("PDST\x01\x00\x00\x00\x07\x00\x00\x00\x02\x00\x00\x00\x01\x00\x00\x00\x01\x00\x00\x00\x02\x00\x01")
	v2 := append([]byte(nil), v1...)
	v2[4] = 2
	for _, c := range []struct {
		name string
		data []byte
		etag uint32
		bad  bool
	}{
		{"palette frame", append(v2[:len(v2):len(v2)], 0, 0), 7, false},
		{"drive frame", append(v2[:len(v2):len(v2)], 0, 3, 'k', 'e', 'y'), 0, false},
		{"no key length", v2, 0, true},
		{"short key", append(v2[:len(v2):len(v2)], 0, 3, 'k'), 0, true},
	} {
		s := PartialState{Etag: 99}
		err := s.UnmarshalBinary(c.data)
		wrongState := (err != nil) != c.bad || s.Etag != c.etag || (s.Last() != nil) != (c.etag != 0)
		if wrongState {
			t.Errorf("%s: etag %d, frame %v, error %v", c.name, s.Etag, s.Last() != nil, err)
		}
	}
}

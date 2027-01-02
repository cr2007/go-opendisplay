package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func jpegWithOrientation(t *testing.T, o uint16, bo binary.AppendByteOrder) string {
	t.Helper()
	var j bytes.Buffer
	if err := jpeg.Encode(&j, image.NewGray(image.Rect(0, 0, 8, 4)), nil); err != nil {
		t.Fatal(err)
	}
	tiff := []byte("II*\x00")
	if bo == binary.BigEndian {
		tiff = []byte("MM\x00*")
	}
	tiff = bo.AppendUint32(tiff, 8)
	tiff = bo.AppendUint16(tiff, 1)
	tiff = bo.AppendUint16(tiff, 0x112)
	tiff = bo.AppendUint16(tiff, 3)
	tiff = bo.AppendUint32(tiff, 1)
	tiff = bo.AppendUint16(tiff, o)
	tiff = bo.AppendUint16(tiff, 0)
	tiff = bo.AppendUint32(tiff, 0)
	app1 := append([]byte("Exif\x00\x00"), tiff...)
	f := append([]byte{0xFF, 0xD8, 0xFF, 0xE1}, binary.BigEndian.AppendUint16(nil, uint16(len(app1)+2))...)
	f = append(append(f, app1...), j.Bytes()[2:]...)
	p := filepath.Join(t.TempDir(), "o.jpg")
	if err := os.WriteFile(p, f, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExifRotation(t *testing.T) {
	for _, c := range []struct {
		o      uint16
		bo     binary.AppendByteOrder
		want   int
		mirror bool
	}{
		{1, binary.LittleEndian, 0, false}, {2, binary.LittleEndian, 0, true},
		{3, binary.LittleEndian, 180, false}, {4, binary.BigEndian, 180, true},
		{5, binary.LittleEndian, 270, true}, {6, binary.LittleEndian, 90, false},
		{7, binary.BigEndian, 90, true}, {8, binary.BigEndian, 270, false},
	} {
		src, o, err := decodeImage(t.Context(), jpegWithOrientation(t, c.o, c.bo))
		if err != nil || o != c.o {
			t.Fatalf("orientation %d: got %d, %v", c.o, o, err)
		}
		img, got := turnUpright(src, 270, o)
		if got != (270+c.want)%360 || (img != src) != c.mirror {
			t.Errorf("orientation %d: %d degrees, mirror %v; want %d, %v", c.o, got, img != src, (270+c.want)%360, c.mirror)
		}
	}
	if o := orientation([]byte("\x89PNG\r\n\x1a\nrest")); o != 0 {
		t.Errorf("PNG: orientation %d, want 0", o)
	}
}

func TestMirror(t *testing.T) {
	src := image.NewNRGBA(image.Rect(5, 7, 8, 9))
	for x := 5; x < 8; x++ {
		for y := 7; y < 9; y++ {
			src.Set(x, y, color.NRGBA{uint8(x), uint8(y), 0, 255})
		}
	}
	got := mirror(src)
	if got.Bounds() != src.Bounds() {
		t.Fatalf("bounds %v, want %v", got.Bounds(), src.Bounds())
	}
	for x := 5; x < 8; x++ {
		for y := 7; y < 9; y++ {
			if r, g, _, _ := got.At(x, y).RGBA(); r>>8 != uint32(12-x) || g>>8 != uint32(y) {
				t.Errorf("(%d,%d) = %d,%d; want %d,%d", x, y, r>>8, g>>8, 12-x, y)
			}
		}
	}
}

// FuzzOrientation reads data as upload reads a file, or for a kind above 0 a right file of w x h
// pixels. A file gives an error, or a picture of the size in its header, and memory for its pixels
// only. It leaves out a picture above 4 Mi pixels.
func FuzzOrientation(f *testing.F) {
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x10, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', '*', 0, 8, 0, 0, 0}, uint8(0), uint8(0), uint8(0))
	f.Add([]byte{0xFF, 0xD8}, uint8(0), uint8(0), uint8(0))
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x10, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', '*', 0, 0xFE, 0xFF, 0xFF, 0x7F}, uint8(0), uint8(0), uint8(0))
	tiff := []byte{'M', 'M', 0, '*', 0, 0, 0, 8, 0, 1, 1, 0x12, 0, 3, 0, 0, 0, 1, 0, 6, 0, 0}
	for kind := range uint8(4) {
		f.Add(tiff, kind, uint8(6), uint8(3))
	}
	f.Fuzz(func(t *testing.T, data []byte, kind, w, h uint8) {
		b := data
		if kind %= 4; kind > 0 {
			data = data[:min(len(data), 1<<15)]
			b = fuzzImage(t, data, kind, 1+int(w), 1+int(h))
		}
		if got, want := orientation(b), tiffOrientation(data); kind == 2 && got != want {
			t.Fatalf("orientation %d, want %d", got, want)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
		pixels := int64(cfg.Width) * int64(cfg.Height)
		if err == nil && pixels > 4<<20 {
			return
		}
		stderr = io.Discard
		defer func() { stderr = os.Stderr }()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		img, err := decodeFrom(bytes.NewReader(b), b, "file")
		runtime.ReadMemStats(&after)
		if n := int64(after.TotalAlloc - before.TotalAlloc); n > 128<<20+64*pixels {
			t.Fatalf("a %d byte file of %dx%d pixels: %d bytes allocated", len(b), cfg.Width, cfg.Height, n)
		}
		if err != nil && kind > 0 {
			t.Fatalf("a right file of kind %d: %v", kind, err)
		}
		if err == nil && img.Bounds().Size() != image.Pt(cfg.Width, cfg.Height) {
			t.Fatalf("the picture is %v, and the header says %dx%d", img.Bounds(), cfg.Width, cfg.Height)
		}
	})
}

// fuzzImage gives a GIF (1), JPEG (2) or PNG (3) file of w x h pixels from data. The GIF has a larger
// screen, and the JPEG has data as its EXIF data.
func fuzzImage(t *testing.T, data []byte, kind uint8, w, h int) []byte {
	m := image.NewPaletted(image.Rect(1, 1, 1+w, 1+h), color.Palette{color.Black, color.Transparent, color.White})
	for i := range min(len(data), len(m.Pix)) {
		m.Pix[i] = data[i] % 3
	}
	var b bytes.Buffer
	var err error
	switch kind {
	case 1:
		err = gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{m}, Delay: []int{0}, Config: image.Config{Width: w + 3, Height: h + 2}})
	case 2:
		err = jpeg.Encode(&b, m, nil)
	case 3:
		err = png.Encode(&b, m)
	}
	if err != nil {
		t.Fatal(err)
	}
	if kind != 2 {
		return b.Bytes()
	}
	exif := binary.BigEndian.AppendUint16([]byte{0xFF, 0xD8, 0xFF, 0xE1}, uint16(8+len(data)))
	exif = append(append(exif, "Exif\x00\x00"...), data...)
	return append(exif, b.Bytes()[2:]...)
}

func TestCutExifGivesNoOrientation(t *testing.T) {
	b, err := os.ReadFile(jpegWithOrientation(t, 6, binary.LittleEndian))
	if err != nil {
		t.Fatal(err)
	}
	app1 := 4 + int(binary.BigEndian.Uint16(b[4:]))
	for n := range app1 {
		if got := orientation(b[:n]); got != 0 {
			t.Fatalf("JPEG cut to %d bytes: orientation %d, want 0", n, got)
		}
	}
	tiff := b[12:app1]
	for n := range 8 + 2 + 12 {
		if got := tiffOrientation(tiff[:n]); got != 0 {
			t.Fatalf("TIFF cut to %d bytes: orientation %d, want 0", n, got)
		}
	}
	if orientation(b[:app1]) != 6 || tiffOrientation(tiff) != 6 {
		t.Fatal("the whole data gives no orientation")
	}
}

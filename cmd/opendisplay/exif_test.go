package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

// jpegWithOrientation writes a small JPEG file with the EXIF orientation o in
// the byte order bo and gives its path.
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
		if got, m := exifRotation(jpegWithOrientation(t, c.o, c.bo)); got != c.want || m != c.mirror {
			t.Errorf("orientation %d: %d degrees, mirror %v; want %d, %v", c.o, got, m, c.want, c.mirror)
		}
	}
	png := filepath.Join(t.TempDir(), "x.png")
	_ = os.WriteFile(png, []byte("\x89PNG\r\n\x1a\nrest"), 0o644)
	if got, m := exifRotation(png); got != 0 || m {
		t.Errorf("PNG: %d degrees, mirror %v; want 0, false", got, m)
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

func FuzzOrientation(f *testing.F) {
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x10, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', '*', 0, 8, 0, 0, 0})
	f.Add([]byte{0xFF, 0xD8})
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x10, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', '*', 0, 0xFE, 0xFF, 0xFF, 0x7F})
	f.Fuzz(func(t *testing.T, b []byte) { _ = orientation(b) })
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

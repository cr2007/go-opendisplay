package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

// jpegWithOrientation writes a small JPEG with an EXIF orientation tag.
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
	tiff = bo.AppendUint32(tiff, 8)     // IFD0 offset
	tiff = bo.AppendUint16(tiff, 1)     // one entry
	tiff = bo.AppendUint16(tiff, 0x112) // Orientation
	tiff = bo.AppendUint16(tiff, 3)     // SHORT
	tiff = bo.AppendUint32(tiff, 1)
	tiff = bo.AppendUint16(tiff, o)
	tiff = bo.AppendUint16(tiff, 0)
	tiff = bo.AppendUint32(tiff, 0) // no next IFD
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
		o    uint16
		bo   binary.AppendByteOrder
		want int
	}{{1, binary.LittleEndian, 0}, {3, binary.LittleEndian, 180}, {6, binary.LittleEndian, 90}, {8, binary.BigEndian, 270}, {5, binary.LittleEndian, 0}} {
		if got := exifRotation(jpegWithOrientation(t, c.o, c.bo)); got != c.want {
			t.Errorf("orientation %d: %d degrees, want %d", c.o, got, c.want)
		}
	}
	png := filepath.Join(t.TempDir(), "x.png")
	_ = os.WriteFile(png, []byte("\x89PNG\r\n\x1a\nrest"), 0o644)
	if got := exifRotation(png); got != 0 {
		t.Errorf("PNG: %d degrees, want 0", got)
	}
}

// orientation reads untrusted file bytes: it must not panic on any input.
func FuzzOrientation(f *testing.F) {
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x10, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', '*', 0, 8, 0, 0, 0})
	f.Add([]byte{0xFF, 0xD8})
	f.Fuzz(func(t *testing.T, b []byte) { _ = orientation(b) })
}

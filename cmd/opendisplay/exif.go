package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
	"io"
	"os"
)

// exifRotation gives the clockwise turn and the mirror flag that the EXIF
// orientation of file asks for. It gives 0 and false for no tag or no file.
func exifRotation(file string) (degrees int, mirrored bool) {
	f, err := os.Open(file)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	head := make([]byte, 128<<10)
	n, _ := io.ReadFull(f, head)
	o := orientation(head[:n])
	return map[uint16]int{3: 180, 4: 180, 5: 270, 6: 90, 7: 90, 8: 270}[o], o == 2 || o == 4 || o == 5 || o == 7
}

// mirror gives a copy of src flipped from left to right.
func mirror(src image.Image) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, src, b.Min, draw.Src)
	for y := range b.Dy() {
		row := dst.Pix[y*dst.Stride : y*dst.Stride+4*b.Dx()]
		for i, j := 0, len(row)-4; i < j; i, j = i+4, j-4 {
			a, b := (*[4]byte)(row[i:]), (*[4]byte)(row[j:])
			*a, *b = *b, *a
		}
	}
	return dst
}

// orientation gives the EXIF orientation tag of the JPEG data b, or 0 when b
// has none or is cut.
func orientation(b []byte) uint16 {
	notJPEG := len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8
	if notJPEG {
		return 0
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		m, n := b[i+1], int(binary.BigEndian.Uint16(b[i+2:]))
		noMoreSegments := m == 0xDA || n < 2 || i+2+n > len(b)
		if noMoreSegments {
			return 0
		}
		if seg := b[i+4 : i+2+n]; m == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		i += 2 + n
	}
	return 0
}

// tiffOrientation gives the orientation tag of the first IFD of the TIFF
// data t, or 0 when t has none or is cut.
func tiffOrientation(t []byte) uint16 {
	if len(t) < 8 {
		return 0
	}
	var bo binary.ByteOrder = binary.LittleEndian
	if string(t[:2]) == "MM" {
		bo = binary.BigEndian
	}
	ifd := int(bo.Uint32(t[4:]))
	if ifd < 8 || ifd > len(t)-2 {
		return 0
	}
	for e := range int(bo.Uint16(t[ifd:])) {
		p := ifd + 2 + 12*e
		if p+12 > len(t) {
			return 0
		}
		if bo.Uint16(t[p:]) == 0x112 && bo.Uint16(t[p+2:]) == 3 {
			return bo.Uint16(t[p+8:])
		}
	}
	return 0
}

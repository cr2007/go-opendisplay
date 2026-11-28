package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
)

// exifRotation reads the EXIF Orientation tag of a JPEG file and returns the
// clockwise rotation, in degrees, that shows the image upright: 0, 90, 180 or
// 270. A file without the tag, a PNG or a damaged header gives 0.
// shortcut: the mirrored orientations (2, 4, 5, 7) give 0; add a flip if a camera writes them.
func exifRotation(file string) int {
	f, err := os.Open(file)
	if err != nil {
		return 0
	}
	defer f.Close()
	head := make([]byte, 128<<10) // EXIF is in APP1, near the start
	n, _ := io.ReadFull(f, head)
	return map[uint16]int{3: 180, 6: 90, 8: 270}[orientation(head[:n])]
}

// orientation finds tag 0x0112 in the APP1 Exif segment of a JPEG head.
func orientation(b []byte) uint16 {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return 0
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		m, n := b[i+1], int(binary.BigEndian.Uint16(b[i+2:]))
		if m == 0xDA || n < 2 || i+2+n > len(b) { // the scan starts, or the segment is cut
			return 0
		}
		if seg := b[i+4 : i+2+n]; m == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		i += 2 + n
	}
	return 0
}

// tiffOrientation reads the Orientation entry of IFD0 in a TIFF header.
func tiffOrientation(t []byte) uint16 {
	if len(t) < 8 {
		return 0
	}
	var bo binary.ByteOrder = binary.LittleEndian
	if string(t[:2]) == "MM" {
		bo = binary.BigEndian
	}
	ifd := int(bo.Uint32(t[4:]))
	if ifd < 8 || ifd+2 > len(t) {
		return 0
	}
	for e := range int(bo.Uint16(t[ifd:])) {
		p := ifd + 2 + 12*e
		if p+12 > len(t) {
			return 0
		}
		if bo.Uint16(t[p:]) == 0x112 && bo.Uint16(t[p+2:]) == 3 { // a SHORT
			return bo.Uint16(t[p+8:])
		}
	}
	return 0
}

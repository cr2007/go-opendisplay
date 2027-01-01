package main

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

// TestDecodeRefusesALongSideBeforeDecode refuses a 1 x 65,536 PNG from its
// header: the file is small, but its pixels and the resize table are not.
func TestDecodeRefusesALongSideBeforeDecode(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 65536))); err != nil {
		t.Fatal(err)
	}
	_, err := decodeFrom(bytes.NewReader(buf.Bytes()), nil, "tall.png")
	if err == nil || !strings.Contains(err.Error(), "65535") {
		t.Fatalf("decode of a 1x65536 PNG (%d bytes): error %v, want the 65535 px side limit", buf.Len(), err)
	}
}

// TestDecodeTakesTheFileFromHead gives a reader that holds only the header of a
// file, and the whole file as head.
func TestDecodeTakesTheFileFromHead(t *testing.T) {
	var asPNG, asJPEG bytes.Buffer
	src := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	if err := errors.Join(png.Encode(&asPNG, src), jpeg.Encode(&asJPEG, src, nil)); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string][]byte{"a.png": asPNG.Bytes(), "a.jpg": asJPEG.Bytes()} {
		img, err := decodeFrom(bytes.NewReader(file[:len(file)-20]), file, name)
		if err != nil || img.Bounds() != src.Rect {
			t.Errorf("decode of %s in head: error %v", name, err)
		}
	}
}

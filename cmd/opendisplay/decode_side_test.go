package main

import (
	"bytes"
	"image"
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

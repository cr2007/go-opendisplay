package icc

import (
	"bytes"
	"testing"
)

// P6: the caller may pass only the head of a large file. Any head that reaches
// into the pixel data gives what the whole file gives, and no error: the
// profile, if any, comes before IDAT. Bug of this class: a0ce0ce (a head cut
// in the pixel data gave "PNG chunk is cut").
func FuzzExtractPNGHead(f *testing.F) {
	f.Add(true, uint16(0))
	f.Add(false, uint16(9))
	f.Fuzz(func(t *testing.T, withProfile bool, cut uint16) {
		var file []byte
		if withProfile {
			file = pngWith(t, chunk("gAMA", []byte{0, 1, 2, 3}), iccpChunk(specs[0].build()))
		} else {
			file = pngWith(t, chunk("gAMA", []byte{0, 1, 2, 3}))
		}
		want, err := Extract(file)
		if err != nil {
			t.Fatal(err)
		}
		idat := bytes.Index(file, []byte("IDAT")) - 4 // the chunk starts with its length
		k := idat + 1 + int(cut)%(len(file)-idat)
		if got, err := Extract(file[:k]); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("head of %d of %d bytes (IDAT at %d): %d bytes, %v; want %d bytes, no error", k, len(file), idat, len(got), err, len(want))
		}
	})
}

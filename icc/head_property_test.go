package icc

import (
	"bytes"
	"errors"
	"runtime"
	"testing"
)

// FuzzExtractPNGHead puts a profile in a PNG file, cut in the pixels, and in two segments of a JPEG
// file, and Extract gives it back. Parse gives an error, or curves from 0 to 1, with little memory.
func FuzzExtractPNGHead(f *testing.F) {
	f.Add([]byte{}, uint16(0))
	above1 := specs[0]
	above1.trc = paraTag(0, -1)
	for i, s := range append(specs[:len(specs):len(specs)], above1) {
		f.Add(s.build(), uint16(9*i))
	}
	f.Fuzz(func(t *testing.T, profile []byte, cut uint16) {
		if len(profile) > 1<<16 {
			return
		}
		// Step 1: Read the profile from the start of a PNG file.
		file := pngWith(t, chunk("gAMA", []byte{0, 1, 2, 3}))
		if len(profile) > 0 {
			file = pngWith(t, chunk("gAMA", []byte{0, 1, 2, 3}), iccpChunk(profile))
		}
		idat := bytes.LastIndex(file, []byte("IDAT")) - 4
		k := idat + 1 + int(cut)%(len(file)-idat)
		if got, err := Extract(file[:k]); err != nil || !bytes.Equal(got, profile) {
			t.Fatalf("head of %d of %d bytes (IDAT at %d): %d bytes, %v; want %d bytes, no error", k, len(file), idat, len(got), err, len(profile))
		}
		// Step 2: Read it from a JPEG file.
		half := len(profile) / 2
		if got, err := Extract(jpegWith(t, app2(2, 2, profile[half:]), app2(1, 2, profile[:half]))); err != nil || !bytes.Equal(got, profile) {
			t.Fatalf("JPEG: %d bytes, %v; want %d bytes, no error", len(got), err, len(profile))
		}
		// Step 3: Parse it.
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		p, err := Parse(profile)
		runtime.ReadMemStats(&after)
		if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
			t.Fatalf("Parse allocated %d bytes for a profile of %d bytes", n, len(profile))
		}
		if err != nil {
			if p != nil || !errors.Is(err, ErrUnsupported) {
				t.Fatalf("Parse gives %v, %v", p, err)
			}
			return
		}
		for c := range p.trc {
			for i, v := range p.trc[c] {
				if !(v >= 0 && v <= 1) {
					t.Fatalf("curve %d gives %v for %d", c, v, i)
				}
			}
		}
		if got := pixel(p, 0, 128, 255); got[3] != 200 {
			t.Fatalf("the alpha became %d", got[3])
		}
	})
}

package imaging

import (
	"bytes"
	"image"
	"reflect"
	"testing"
)

// checkRegion compares the result of ComputePartialRegion for now with last: a full frame for no last
// frame of the same size, else a box of whole bytes that holds each changed pixel.
func checkRegion(t *testing.T, now, last *image.Paletted, r image.Rectangle, result PartialResult) {
	t.Helper()
	if last == nil || last.Rect != now.Rect {
		if result != PartialFallbackFull {
			t.Fatalf("result %d for a last frame of another size", result)
		}
		return
	}
	changed := 0
	for i := range now.Pix {
		if now.Pix[i] == last.Pix[i] {
			continue
		}
		changed++
		if at := image.Pt(i%now.Stride, i/now.Stride); !at.In(r) {
			t.Fatalf("the changed pixel %v is not in the region %v", at, r)
		}
	}
	want := PartialRegion
	if changed == 0 {
		want = PartialNoChange
	}
	wrongRegion := result != want || !r.In(now.Rect) || r.Min.X%8 != 0 || r.Max.X%8 != 0
	if wrongRegion {
		t.Fatalf("result %d, region %v for %d changed pixels", result, r, changed)
	}
}

// FuzzPartialStateUnmarshal reads a state file: a refused file leaves an empty state, and another one
// gives the same bytes again and the right partial region.
func FuzzPartialStateUnmarshal(f *testing.F) {
	var s PartialState
	s.Commit(0xDEADBEEF, paletted(16, 2, make([]byte, 32)))
	seed, _ := s.MarshalBinary()
	f.Add(seed)
	f.Add(seed[:len(seed)-1])
	for _, c := range loadGolden(f).Partial {
		if c.Kind == "state" {
			f.Add(c.Out)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var s PartialState
		err := s.UnmarshalBinary(data)
		empty := reflect.DeepEqual(s, PartialState{})
		if err != nil && !empty {
			t.Fatalf("%v, but the state holds %+v", err, s)
		}
		driveFrame := err == nil && data[4] == partialKeyVersion && empty
		if err != nil || driveFrame {
			return
		}
		last, now := s.Last(), paletted(16, 2, nil)
		if s.Etag == 0 {
			last = nil
		}
		for _, support := range []PartialUpdateSupport{PartialRegions, PartialFullFrame} {
			r, result := ComputePartialRegion(now, &s, support, SchemeMono)
			checkRegion(t, now, last, r, result)
		}
		out, err := s.MarshalBinary()
		data = bytes.Clone(data)
		data[4] = partialVersion
		if err != nil || !bytes.Equal(out, data[:len(out)]) {
			t.Fatalf("round trip: %x, %x, %v", out, data, err)
		}
	})
}

// boundingRectScan is BoundingRect before the row compare. It is the oracle.
func boundingRectScan(old, new *image.Paletted) (r image.Rectangle, ok bool) {
	w, h := new.Rect.Dx(), new.Rect.Dy()
	if old.Rect.Size() != new.Rect.Size() {
		return image.Rectangle{}, false
	}
	r = image.Rectangle{Min: image.Pt(w, h)}
	for y := range h {
		o := old.Pix[old.PixOffset(old.Rect.Min.X, old.Rect.Min.Y+y):][:w]
		n := new.Pix[new.PixOffset(new.Rect.Min.X, new.Rect.Min.Y+y):][:w]
		for x := range n {
			if o[x] != n[x] {
				r.Min.X, r.Min.Y = min(r.Min.X, x), min(r.Min.Y, y)
				r.Max.X, r.Max.Y = max(r.Max.X, x+1), max(r.Max.Y, y+1)
			}
		}
	}
	return r, r.Min.X < r.Max.X
}

// subFrame gives a w x h frame at (x, y) inside a larger frame of noise.
func subFrame(x, y, w, h int, seed byte) *image.Paletted {
	big := image.NewPaletted(image.Rect(-2, -1, x+w+5, y+h+3), nil)
	for i := range big.Pix {
		big.Pix[i] = byte(i*7) ^ seed
	}
	return big.SubImage(image.Rect(x, y, x+w, y+h)).(*image.Paletted)
}

func FuzzBoundingRect(f *testing.F) {
	f.Add(uint8(15), uint8(3), uint8(1), []byte{})
	f.Add(uint8(15), uint8(3), uint8(2), []byte{0, 5, 17, 63})
	f.Add(uint8(39), uint8(11), uint8(0x83), []byte{9})
	f.Fuzz(func(t *testing.T, wb, hb, shift uint8, flips []byte) {
		w, h := int(wb%40)+1, int(hb%12)+1
		old := subFrame(int(shift%5), 1, w, h, 1)
		new := subFrame(int(shift/5%3), 0, w+int(shift>>7), h, 2)
		for y := range h {
			for x := range min(w, new.Rect.Dx()) {
				new.SetColorIndex(new.Rect.Min.X+x, new.Rect.Min.Y+y, old.ColorIndexAt(old.Rect.Min.X+x, old.Rect.Min.Y+y))
			}
		}
		for i, b := range flips {
			p := (int(b)*31 + i) % (w * h)
			x, y := new.Rect.Min.X+p%w, new.Rect.Min.Y+p/w
			new.SetColorIndex(x, y, new.ColorIndexAt(x, y)+1)
		}
		got, ok := BoundingRect(old, new)
		want, wantOK := boundingRectScan(old, new)
		if got != want || ok != wantOK {
			t.Fatalf("BoundingRect = %v %v, want %v %v", got, ok, want, wantOK)
		}
		if old.Rect.Size() != new.Rect.Size() {
			return
		}
		changed := 0
		for y := range h {
			for x := range w {
				if new.ColorIndexAt(new.Rect.Min.X+x, new.Rect.Min.Y+y) != old.ColorIndexAt(old.Rect.Min.X+x, old.Rect.Min.Y+y) {
					changed++
				}
			}
		}
		if s, want := ChangedShare(old, new), float64(changed)/float64(w*h); s != want {
			t.Fatalf("ChangedShare = %v, want %v", s, want)
		}
	})
}

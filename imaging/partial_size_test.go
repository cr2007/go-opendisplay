package imaging

import (
	"bytes"
	"image"
	"testing"
)

func TestLastRefusesSizeThatWrapsOn32Bit(t *testing.T) {
	b, err := (&PartialState{Etag: 1, lastImage: make([]byte, 32), width: 1<<32 - 16, height: 1<<32 - 2, bytesPerPixel: 1}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var s PartialState
	if err := s.UnmarshalBinary(b); err != nil {
		return
	}
	if p := s.Last(); p != nil {
		t.Errorf("Last gives a %v frame with stride %d for a state of %dx%d pixels", p.Rect, p.Stride, s.width, s.height)
	}
}

func TestCommitReusesTheFrame(t *testing.T) {
	a, b := paletted(16, 2, make([]byte, 32)), paletted(16, 2, bytes.Repeat([]byte{1}, 32))
	var s PartialState
	s.Commit(1, a)
	if n := testing.AllocsPerRun(10, func() { s.Commit(2, b) }); n != 0 {
		t.Errorf("Commit of a same-size frame: %v allocations, want 0", n)
	}
	if last := s.Last(); s.Etag != 2 || !bytes.Equal(last.Pix, b.Pix) {
		t.Errorf("Last after Commit = etag %d %v, want 2 %v", s.Etag, last.Pix, b.Pix)
	}
	s.Commit(3, s.Last().SubImage(image.Rect(2, 1, 10, 2)).(*image.Paletted))
	if last := s.Last(); last.Rect.Dx() != 8 || !bytes.Equal(last.Pix, b.Pix[18:26]) {
		t.Errorf("Commit of a part of Last = %v %v, want 8 pixels %v", last.Rect, last.Pix, b.Pix[18:26])
	}
}

func TestCommitAllocatesOnceForALargerFrame(t *testing.T) {
	small, large := paletted(16, 2, nil), paletted(100, 10, nil)
	var s PartialState
	n := testing.AllocsPerRun(10, func() {
		s = PartialState{}
		s.Commit(1, small)
		s.Commit(2, large)
	})
	if n != 2 {
		t.Errorf("Commit of a 16x2 frame, then of a 100x10 frame: %v allocations, want 2", n)
	}
}

func TestBoundingRectOfEmptyFrames(t *testing.T) {
	if r, ok := BoundingRect(paletted(0, 3, nil), paletted(0, 3, nil)); ok {
		t.Errorf("BoundingRect of two identical 0x3 frames = %v, true; want false", r)
	}
}

func TestEncodeSegmentWirePacksEachSize(t *testing.T) {
	frame := paletted(12, 6, nil)
	for _, sc := range []struct {
		scheme ColorScheme
		bpp    int
	}{{SchemeMono, 1}, {SchemeBWRY, 2}, {SchemeGray16, 4}} {
		ppb := 8 / sc.bpp
		for i := range frame.Pix {
			frame.Pix[i] = uint8(i*7) % uint8(1<<sc.bpp)
		}
		for _, size := range []image.Point{{1, 1}, {3, 3}, {5, 2}, {7, 1}, {8, 2}, {9, 1}} {
			r := image.Rectangle{Max: size}.Add(image.Pt(1, 1))
			got, err := EncodeSegmentWire(frame, r, sc.scheme)
			want := make([]byte, (size.X*size.Y+ppb-1)/ppb)
			i := 0
			rows(frame.SubImage(r).(*image.Paletted), func(row []uint8) {
				for _, v := range row {
					want[i/ppb] |= v << (8 - sc.bpp*(i%ppb+1))
					i++
				}
			})
			exactBytes := err == nil && bytes.Equal(got, want) && cap(got) == len(want)
			if !exactBytes {
				t.Errorf("scheme %d segment %v: % x cap %d, %v; want % x cap %d", sc.scheme, r, got, cap(got), err, want, len(want))
			}
		}
	}
}

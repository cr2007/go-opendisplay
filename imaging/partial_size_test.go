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

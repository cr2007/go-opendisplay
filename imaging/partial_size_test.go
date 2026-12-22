package imaging

import "testing"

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

package imaging

import (
	"image"
	"testing"
)

// TestFitRefusesALongSide refuses a source side above MaxSide: the resize
// table grows with each pixel of a side (ADR 9 item 22).
func TestFitRefusesALongSide(t *testing.T) {
	for _, c := range []struct {
		w, h int
		ok   bool
	}{{1, MaxSide, true}, {MaxSide, 1, true}, {1, MaxSide + 1, false}, {MaxSide + 1, 1, false}} {
		_, err := Fit(image.NewRGBA(image.Rect(0, 0, c.w, c.h)), 800, 480, FitStretch)
		if (err == nil) != c.ok {
			t.Errorf("Fit of %dx%d: error %v, want ok %t", c.w, c.h, err, c.ok)
		}
	}
}

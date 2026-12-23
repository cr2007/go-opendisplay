package screen_test

import (
	"image/png"
	"os"
	"testing"

	"github.com/cr2007/go-opendisplay/screen"
)

func TestSmallCanvasGolden(t *testing.T) {
	const path = "testdata/small-296x128.png"
	got := smallStatus()
	if os.Getenv("UPDATE_GOLDEN") != "" {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, got.Paletted); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if want.Bounds() != got.Bounds() {
		t.Fatalf("golden is %v, canvas %v", want.Bounds(), got.Bounds())
	}
	diff := 0
	for y := range got.Bounds().Dy() {
		for x := range got.Bounds().Dx() {
			r, _, _, _ := want.At(x, y).RGBA()
			if (r == 0) != (got.ColorIndexAt(x, y) == 1) {
				diff++
			}
		}
	}
	if diff > 0 {
		t.Errorf("%d px differ from %s", diff, path)
	}
}

func TestSmallCanvasLimits(t *testing.T) {
	full := func(h int) int { return screen.NewSize(296, h, false).FullView("Title", "").Dy() }
	quad := func(h int) int {
		c := screen.NewSize(296, h, false)
		return c.Quadrant(c.Mashup2x2()[0], "Title", "").Dy()
	}
	if full(70) > 0 || full(71) <= 0 {
		t.Errorf("FullView box height %d at 70 and %d at 71", full(70), full(71))
	}
	if quad(135) > 0 || quad(136) <= 0 {
		t.Errorf("Quadrant box height %d at 135 and %d at 136", quad(135), quad(136))
	}
}

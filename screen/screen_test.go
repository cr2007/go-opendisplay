package screen

import (
	"bytes"
	"encoding/json"
	"image"
	"os"
	"testing"
)

func tilesJSON(t *testing.T) map[string][]string {
	t.Helper()
	b, err := os.ReadFile("testdata/tiles.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]struct {
		Ink []string `json:"ink"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for k, v := range m {
		out[k] = v.Ink
	}
	return out
}

var grayNames = map[Gray]string{
	Gray10: "gray-10-1bit", Gray15: "gray-15-1bit", Gray20: "gray-20-1bit", Gray25: "gray-25-1bit",
	Gray30: "gray-30-1bit", Gray35: "gray-35-1bit", Gray40: "gray-40-1bit", Gray45: "gray-45-1bit",
	Gray50: "gray-50-1bit", Gray55: "gray-55-1bit", Gray60: "gray-60-1bit", Gray65: "gray-65-1bit",
	Gray70: "gray-70-1bit", Gray75: "gray-75-1bit", Checker: "checker-1bit",
}

func TestTilesMatchFramework(t *testing.T) {
	want := tilesJSON(t)
	for g, name := range grayNames {
		for y := range 16 {
			for x := range 16 {
				if got, w := g.Ink(x, y), want[name][y][x] == '1'; got != w {
					t.Fatalf("%s at (%d,%d): ink %v, want %v", name, x, y, got, w)
				}
			}
		}
	}
	for x := range 16 {
		if !Black.Ink(x, x) || White.Ink(x, x) {
			t.Fatal("black and white must be solid")
		}
	}
}

func TestDarkTileIsInvert(t *testing.T) {
	for g := range grayNames {
		m := g.Mirror()
		if g != Checker && m == g {
			t.Fatalf("%v mirrors to itself", g)
		}
		for y := range 16 {
			for x := range 16 {
				if g != Checker && m.Ink(x, y) == g.Ink(x, y) {
					t.Fatalf("tile of mirror(%v) is not the invert of %v at (%d,%d)", g, g, x, y)
				}
			}
		}
	}
	light, dark := New(false), New(true)
	r := image.Rect(3, 5, 60, 40)
	light.Fill(r, Gray30, 10)
	dark.Fill(r, Gray30, 10)
	for i := range light.Pix {
		if light.Pix[i] == dark.Pix[i] {
			t.Fatalf("pixel %d is the same in light and dark", i)
		}
	}
}

func TestTilePhaseStartsAtElement(t *testing.T) {
	c := New(false)
	r := image.Rect(275, 58, 300, 90)
	c.Fill(r, Gray55, 0)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if got, want := c.ink(x, y), Gray55.Ink(x-r.Min.X, y-r.Min.Y); got != want {
				t.Fatalf("(%d,%d): ink %v, want tile phase from the top-left", x, y, got)
			}
		}
	}
	if c.ink(r.Min.X-1, r.Min.Y) || c.ink(r.Max.X, r.Min.Y) {
		t.Fatal("fill leaks out of its rectangle")
	}
}

func TestRoundedCorner(t *testing.T) {
	c := New(false)
	c.Fill(image.Rect(0, 0, 40, 40), Black, 10)
	roundedCorner := !c.ink(0, 0) && !c.ink(1, 1) && c.ink(3, 3) && c.ink(10, 0) && c.ink(20, 20)
	if !roundedCorner {
		t.Fatal("corner mask is wrong")
	}
}

func TestPaletteIsWhiteBlack(t *testing.T) {
	c := New(false)
	if c.Bounds() != image.Rect(0, 0, Width, Height) || len(c.Palette) != 2 {
		t.Fatal("canvas must be 800x480 with two colours")
	}
	r, g, b, _ := c.Palette[0].RGBA()
	white := r == 0xffff && g == 0xffff && b == 0xffff
	if !white {
		t.Fatal("index 0 must be white")
	}
}

func TestItemChipGreyAndIndex(t *testing.T) {
	draw := func(emphasis int, index string) *Canvas {
		c := New(false)
		c.Item(20, 20, emphasis, index, "", "")
		return c
	}
	for emphasis, grey := range map[int]Gray{1: Gray70, 2: Gray40, 3: Gray20} {
		want := New(false)
		want.Fill(image.Rect(20, 20, 30, 20+TitleSmall.LineHeight), grey, 3)
		if !bytes.Equal(draw(emphasis, "").Pix, want.Pix) {
			t.Errorf("emphasis %d: the chip is not %v", emphasis, grey)
		}
	}
	if bytes.Equal(draw(1, "7").Pix, draw(1, "").Pix) {
		t.Error("an index draws nothing")
	}
}

func TestProgressBarEmphasisAndPercentRange(t *testing.T) {
	draw := func(pct, emphasis int) []uint8 {
		c := New(false)
		c.ProgressBar(20, 20, 200, "a", "", pct, emphasis)
		return c.Pix
	}
	if !bytes.Equal(draw(150, 1), draw(100, 1)) || !bytes.Equal(draw(-20, 1), draw(0, 1)) {
		t.Error("a percent out of 0 to 100 is not clamped")
	}
	twoBarsAlike := bytes.Equal(draw(50, 1), draw(50, 2)) || bytes.Equal(draw(50, 2), draw(50, 3)) ||
		bytes.Equal(draw(50, 1), draw(50, 3))
	if twoBarsAlike {
		t.Error("emphasis 1, 2 and 3 do not give 3 bars")
	}
}

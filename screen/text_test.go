package screen

import (
	"image"
	"testing"
)

const sample = "The quick brown fox, 0123456789% (Pt=3.2)!"

// A pixel font at its design size must raster with no grey at all, so the
// 50 percent threshold changes nothing.
func TestPixelFontsAreCrisp(t *testing.T) {
	for _, st := range []Style{
		{TRMNL12, 12, 12}, {TRMNL12Bold, 12, 12}, {TRMNL16, 16, 16},
		{TRMNL16Bold, 16, 16}, {TRMNL21, 21, 21}, {TRMNL21Bold, 21, 21},
	} {
		m, _ := st.raster(30, 40, sample)
		ink := 0
		for _, a := range m.Pix {
			switch a {
			case 0:
			case 255:
				ink++
			default:
				t.Fatalf("%s: grey coverage %d", st.Font.file, a)
			}
		}
		if ink == 0 {
			t.Fatalf("%s: no ink", st.Font.file)
		}
	}
}

// The canvas holds only palette indices 0 and 1 after text, Inter included.
func TestTextUsesTwoIndices(t *testing.T) {
	c := New(false)
	c.Text(10, 10, ValueLarge, "98%")
	c.StrokedText(10, 100, TitleBarText, sample)
	for _, v := range c.Pix {
		if v > 1 {
			t.Fatalf("palette index %d", v)
		}
	}
}

func TestKerningScalesWithSize(t *testing.T) {
	// TRMNL12 kerns "Pa" by 86 font units: 1 px at 12 px (1032 units per em).
	if w := Description.Width("Pa"); w != 13 {
		t.Fatalf(`width of "Pa" = %d, want 7 + 7 - 1 = 13`, w)
	}
}

func TestDarkDemoIsInvert(t *testing.T) {
	light, dark := Demo(false), Demo(true)
	for i := range light.Pix {
		if light.Pix[i] == dark.Pix[i] {
			t.Fatalf("pixel %d is the same in light and dark", i)
		}
	}
}

func TestMashup2x2(t *testing.T) {
	c := New(false)
	cells := c.Mashup2x2()
	want := [4]image.Rectangle{
		image.Rect(10, 10, 395, 235), image.Rect(405, 10, 790, 235),
		image.Rect(10, 245, 395, 470), image.Rect(405, 245, 790, 470),
	}
	if cells != want {
		t.Fatalf("cells %v, want %v", cells, want)
	}
	// Corner dots of the first cell (mixins/_outline-dots.scss).
	for _, p := range []image.Point{{18, 10}, {14, 11}, {11, 14}, {10, 18}, {22, 10}, {394, 22}} {
		if !c.ink(p.X, p.Y) {
			t.Fatalf("no dot at %v", p)
		}
	}
	if c.ink(10, 10) || c.ink(20, 10) {
		t.Fatal("dot where the frame has none")
	}
	lay := c.Quadrant(cells[0], "Title", "")
	if lay != image.Rect(20, 20, 385, 193) {
		t.Fatalf("quadrant layout %v", lay)
	}
}

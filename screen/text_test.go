package screen

import (
	"image"
	"slices"
	"testing"
)

const sample = "The quick brown fox, 0123456789% (Pt=3.2)!"

func TestPixelFontsAreCrisp(t *testing.T) {
	for _, st := range []Style{
		{Font: TRMNL12, Size: 12, LineHeight: 12}, {Font: TRMNL12Bold, Size: 12, LineHeight: 12}, {Font: TRMNL16, Size: 16, LineHeight: 16},
		{Font: TRMNL16Bold, Size: 16, LineHeight: 16}, {Font: TRMNL21, Size: 21, LineHeight: 21}, {Font: TRMNL21Bold, Size: 21, LineHeight: 21},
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

func TestNewSizeLayoutsFollowTheCanvas(t *testing.T) {
	c := NewSize(1200, 825, false)
	if c.Bounds() != image.Rect(0, 0, 1200, 825) {
		t.Fatalf("bounds %v", c.Bounds())
	}
	if lay := c.FullView("Title", ""); lay != image.Rect(10, 10, 1190, 765) {
		t.Fatalf("full view layout %v", lay)
	}
	if cells := c.Mashup2x2(); cells[3] != image.Rect(605, 417, 1190, 814) {
		t.Fatalf("last mashup cell %v", cells[3])
	}
	c.Item(780, 300, 1, "", "WWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWW", "")
	ink := false
	for y := 300; y < 300+TitleSmall.LineHeight; y++ {
		for x := 800; x < 1200; x++ {
			ink = ink || c.ink(x, y)
		}
	}
	if !ink {
		t.Fatal("Item clips its title at x 800, not at the canvas edge")
	}
}

func TestNewSizeOgEqualsNew(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, b := New(dark), NewSize(Width, Height, dark)
		a.FullView("Title", "inst")
		b.FullView("Title", "inst")
		if !slices.Equal(a.Pix, b.Pix) {
			t.Fatalf("dark %v: NewSize(800, 480) differs from New", dark)
		}
	}
}

func TestNewSizeRefusesEmpty(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewSize(0, 480) did not panic")
		}
	}()
	NewSize(0, 480, false)
}

func TestInterBoldDrawsMoreInk(t *testing.T) {
	ink := func(f *Font) (n int) {
		c := NewSize(330, 40, false)
		st := ValueSmall
		st.Font = f
		c.Text(8, 4, st, "Checks passing 98%")
		for _, v := range c.Pix {
			n += int(v)
		}
		return n
	}
	if regular, bold := ink(Inter), ink(InterBold); bold <= regular {
		t.Errorf("InterBold ink %d, Inter ink %d", bold, regular)
	}
}

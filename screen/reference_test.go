package screen

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"sort"
	"testing"
)

// The reference is the framework's Chromium baseline
// test/visual/__screenshots__/linux/compositions.spec/composition-1bit.png
// at v3.4.7. It is not strict 1 bit (Inter text carries antialiasing), so
// the test thresholds it at 50 percent luma.
func loadReference(t *testing.T) [][]bool {
	t.Helper()
	f, err := os.Open("testdata/composition-1bit.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, Width, Height) {
		t.Fatalf("reference is %v", img.Bounds())
	}
	ink := make([][]bool, Height)
	for y := range ink {
		ink[y] = make([]bool, Width)
		for x := range ink[y] {
			r, g, b, _ := img.At(x, y).RGBA()
			ink[y][x] = (299*r+587*g+114*b)/1000 < 0x8000
		}
	}
	return ink
}

// omitted is the box of the progress dots, which this package does not draw.
var omitted = image.Rect(405, 350, 500, 378)

var kindNames = map[kind]string{0: "background", kindTile: "tile fills", kindBorder: "borders and dotted frames",
	kindPixelText: "pixel-font text", kindInterText: "Inter text", 255: "omitted (progress dots)"}

// TestReferenceComposition rebuilds the composition and counts the pixels
// that differ from the reference, by the kind of the element that covers
// them. Text wins over borders, borders over tiles.
func TestReferenceComposition(t *testing.T) {
	ref := loadReference(t)
	c := New(false)
	var marks []mark
	c.marks = &marks
	demo(c)

	kindAt := func(x, y int) kind {
		p := image.Pt(x, y)
		if p.In(omitted) {
			return 255
		}
		best := kind(0)
		for _, m := range marks {
			if p.In(m.r) && m.k > best {
				best = m.k
			}
		}
		return best
	}
	counts := map[kind]int{}
	diff := image.NewPaletted(c.Rect, color.Palette{color.White, color.Black, color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}})
	var bad []image.Point
	for y := range Height {
		for x := range Width {
			got := c.ink(x, y)
			if got {
				diff.SetColorIndex(x, y, 1)
			}
			if got == ref[y][x] {
				continue
			}
			k := kindAt(x, y)
			counts[k]++
			if got {
				diff.SetColorIndex(x, y, 2) // extra ink
			} else {
				diff.SetColorIndex(x, y, 3) // missing ink
			}
			if k != 255 {
				bad = append(bad, image.Pt(x, y))
			}
		}
	}
	keys := []kind{kindTile, kindBorder, kindPixelText, kindInterText, 0, 255}
	for _, k := range keys {
		t.Logf("%-26s %5d px differ", kindNames[k], counts[k])
	}
	for _, cl := range clusters(bad, 3) {
		t.Logf("cluster %v: %d px, %s", cl.r, cl.n, kindNames[kindAt(cl.r.Min.X, cl.r.Min.Y)])
	}
	if out := os.Getenv("SCREEN_DIFF"); out != "" {
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, diff); err != nil {
			t.Fatal(err)
		}
	}
	limits := map[kind]int{kindTile: 6, kindBorder: 9, kindPixelText: 0, 0: 0}
	for k, n := range limits {
		if counts[k] > n {
			t.Errorf("%s: %d px differ, limit %d", kindNames[k], counts[k], n)
		}
	}
}

type cluster struct {
	r image.Rectangle
	n int
}

// clusters groups points that lie within dist px of each other.
func clusters(pts []image.Point, dist int) []cluster {
	var out []cluster
	for _, p := range pts {
		pr := image.Rectangle{p, p.Add(image.Pt(1, 1))}
		merged := -1
		for i := range out {
			if out[i].r.Inset(-dist).Overlaps(pr) {
				if merged < 0 {
					out[i].r, out[i].n = out[i].r.Union(pr), out[i].n+1
					merged = i
				} else {
					out[merged].r, out[merged].n = out[merged].r.Union(out[i].r), out[merged].n+out[i].n
					out[i].n = 0
				}
			}
		}
		if merged < 0 {
			out = append(out, cluster{pr, 1})
		}
		kept := out[:0]
		for _, c := range out {
			if c.n > 0 {
				kept = append(kept, c)
			}
		}
		out = kept
	}
	sort.Slice(out, func(i, j int) bool { return out[i].n > out[j].n })
	return out
}

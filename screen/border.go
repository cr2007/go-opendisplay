package screen

import "image"

var levelArt = map[int][2]string{
	2: {".####_.####_", "##_.####_.##"},
	3: {".##_.##_", "_.##_.##"},
	4: {"#.", ".#"},
	5: {"#.._#.._", "_#.._#.."},
	6: {"#...._#...._", ".._#...._#.."},
}

// Rule paints a border line of level 1 to 7 over r: vertical when r is
// taller than wide, else horizontal. The art starts at the top-left of r. A 1 px
// line shows row 0 of the art. Divider levels: .divider 6, --on-light 5,
// --on-dark 3, --on-black 2 (elements/_divider.scss).
func (c *Canvas) Rule(r image.Rectangle, level int) {
	c.mark(r, kindBorder)
	art, ok := levelArt[level]
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			u, v := x-r.Min.X, y-r.Min.Y
			if r.Dx() < r.Dy() {
				u, v = v, u
			}
			switch {
			case level <= 1:
				c.set(x, y, true)
			case !ok:
				c.set(x, y, false)
			default:
				row := art[v&1]
				switch row[u%len(row)] {
				case '#':
					c.set(x, y, true)
				case '.':
					c.set(x, y, false)
				}
			}
		}
	}
}

// Divider paints the .divider line: 1 px high, border level 6.
func (c *Canvas) Divider(x, y, w int) {
	c.Rule(image.Rect(x, y, x+w, y+1), 6)
}

// StrokeRounded paints a 1 px solid black border on the edge of r with
// rounded corners, as "border: 1px solid" with border-radius.
func (c *Canvas) StrokeRounded(r image.Rectangle, radius int) {
	c.mark(r, kindBorder)
	in := r.Inset(1)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		x0, x1 := span(r, radius, y)
		h0, h1 := span(in, radius-1, y)
		for x := x0; x < x1; x++ {
			if x < h0 || x >= h1 {
				c.set(x, y, true)
			}
		}
	}
}

// DottedFrame paints the 1-bit dotted outline of a mashup cell and of the
// outline utility on the border box r (mixins/_outline-dots.scss): 1 px dots
// every 4 px on each edge from 12 px after the corner, and four dots that
// round each corner.
func (c *Canvas) DottedFrame(r image.Rectangle) {
	c.mark(r, kindBorder)
	w, h := r.Dx(), r.Dy()
	dot := func(x, y int) {
		c.set(r.Min.X+x, r.Min.Y+y, true)
	}
	for x := 12; x < w-12; x += 4 {
		dot(x, 0)
		dot(x, h-1)
	}
	for y := 12; y < h-12; y += 4 {
		dot(0, y)
		dot(w-1, y)
	}
	for _, p := range []image.Point{{8, 0}, {4, 1}, {1, 4}, {0, 8}} {
		dot(p.X, p.Y)
		dot(w-1-p.X, p.Y)
		dot(p.X, h-1-p.Y)
		dot(w-1-p.X, h-1-p.Y)
	}
}

// Package screen paints status screens as exact 1-bit pixels by the rules of
// the TRMNL framework v3.4.7 (profile "screen--og screen--1bit", 800x480; NewSize
// makes other sizes). It needs no browser. Coordinates are device pixels, origin
// top-left.
package screen

import (
	"image"
	"image/color"
	"sort"
)

// The size of the og screen.
const (
	Width  = 800
	Height = 480
)

// Gray is a framework colour token at 1 bit.
type Gray int

// The tokens. Each grey paints as a 16x16 black-on-white tile.
const (
	Black Gray = iota
	Gray10
	Gray15
	Gray20
	Gray25
	Gray30
	Gray35
	Gray40
	Gray45
	Gray50
	Gray55
	Gray60
	Gray65
	Gray70
	Gray75
	White
	Checker
)

var tiles = [...][16]uint16{
	Gray10:  {0xEEEE, 0xFFFF, 0xFFFF, 0xFFFF, 0xEEEE, 0xFFFF, 0xFFFF, 0xFFFF, 0xEEEE, 0xFFFF, 0xFFFF, 0xFFFF, 0xEEEE, 0xFFFF, 0xFFFF, 0xFFFF},
	Gray15:  {0xEEEE, 0xFFFF, 0xBBBB, 0xFFFF, 0xEEEE, 0xFFFF, 0xBBBB, 0xFFFF, 0xEEEE, 0xFFFF, 0xBBBB, 0xFFFF, 0xEEEE, 0xFFFF, 0xBBBB, 0xFFFF},
	Gray20:  {0xAAAA, 0xFFFF, 0xBBBB, 0xFFFF, 0xAAAA, 0xFFFF, 0xBBBB, 0xFFFF, 0xAAAA, 0xFFFF, 0xBBBB, 0xFFFF, 0xAAAA, 0xFFFF, 0xBBBB, 0xFFFF},
	Gray25:  {0xAAAA, 0xFFFF, 0xAAAA, 0xFFFF, 0xAAAA, 0xFFFF, 0xAAAA, 0xFFFF, 0xAAAA, 0xFFFF, 0xAAAA, 0xFFFF, 0xAAAA, 0xFFFF, 0xAAAA, 0xFFFF},
	Gray30:  {0xAAAA, 0x7777, 0xAAAA, 0xFFFF, 0xAAAA, 0x7777, 0xAAAA, 0xFFFF, 0xAAAA, 0x7777, 0xAAAA, 0xFFFF, 0xAAAA, 0x7777, 0xAAAA, 0xFFFF},
	Gray35:  {0xAAAA, 0x7777, 0xAAAA, 0xDDDD, 0xAAAA, 0x7777, 0xAAAA, 0xDDDD, 0xAAAA, 0x7777, 0xAAAA, 0xDDDD, 0xAAAA, 0x7777, 0xAAAA, 0xDDDD},
	Gray40:  {0xAAAA, 0x5555, 0xAAAA, 0xDDDD, 0xAAAA, 0x5555, 0xAAAA, 0xDDDD, 0xAAAA, 0x5555, 0xAAAA, 0xDDDD, 0xAAAA, 0x5555, 0xAAAA, 0xDDDD},
	Gray45:  {0x5555, 0xAAAA, 0x5555, 0x2222, 0x5555, 0xAAAA, 0x5555, 0x2222, 0x5555, 0xAAAA, 0x5555, 0x2222, 0x5555, 0xAAAA, 0x5555, 0x2222},
	Gray50:  {0x5555, 0x8888, 0x5555, 0x2222, 0x5555, 0x8888, 0x5555, 0x2222, 0x5555, 0x8888, 0x5555, 0x2222, 0x5555, 0x8888, 0x5555, 0x2222},
	Gray55:  {0x5555, 0x8888, 0x5555, 0x0000, 0x5555, 0x8888, 0x5555, 0x0000, 0x5555, 0x8888, 0x5555, 0x0000, 0x5555, 0x8888, 0x5555, 0x0000},
	Gray60:  {0x5555, 0x0000, 0x5555, 0x0000, 0x5555, 0x0000, 0x5555, 0x0000, 0x5555, 0x0000, 0x5555, 0x0000, 0x5555, 0x0000, 0x5555, 0x0000},
	Gray65:  {0x5555, 0x0000, 0x4444, 0x0000, 0x5555, 0x0000, 0x4444, 0x0000, 0x5555, 0x0000, 0x4444, 0x0000, 0x5555, 0x0000, 0x4444, 0x0000},
	Gray70:  {0x1111, 0x0000, 0x4444, 0x0000, 0x1111, 0x0000, 0x4444, 0x0000, 0x1111, 0x0000, 0x4444, 0x0000, 0x1111, 0x0000, 0x4444, 0x0000},
	Gray75:  {0x1111, 0x0000, 0x0000, 0x0000, 0x1111, 0x0000, 0x0000, 0x0000, 0x1111, 0x0000, 0x0000, 0x0000, 0x1111, 0x0000, 0x0000, 0x0000},
	Checker: {0x5555, 0xAAAA, 0x5555, 0xAAAA, 0x5555, 0xAAAA, 0x5555, 0xAAAA, 0x5555, 0xAAAA, 0x5555, 0xAAAA, 0x5555, 0xAAAA, 0x5555, 0xAAAA},
}

// Ink tells if the tile of g is black at tile position (x, y). The tile
// repeats every 16 px.
func (g Gray) Ink(x, y int) bool {
	switch g {
	case Black:
		return true
	case White:
		return false
	}
	return tiles[g][y&15]>>(15-x&15)&1 == 1
}

// Mirror is the token that dark mode paints for g: the list
// black, 10, 15, ..., 75, white reversed (config/_tokens.scss). Checker has
// no mirror token.
func (g Gray) Mirror() Gray {
	if g == Checker {
		return g
	}
	return White - g
}

// Canvas is a black and white screen: 800x480 from [New], any size from
// [NewSize]. Palette index 0 is white, 1 is black.
//
// Dark mode: the framework mirrors every token. At 1 bit the tile of the
// mirror token is the bit-invert of the tile (true for all 8 pairs), and the
// border levels and the text colours mirror the same way. So a dark canvas
// inverts each pixel that it paints.
type Canvas struct {
	*image.Paletted
	Dark bool

	clip  image.Rectangle
	marks *[]mark
}

type kind uint8

const (
	kindTile kind = iota + 1
	kindBorder
	kindPixelText
	kindInterText
)

type mark struct {
	r image.Rectangle
	k kind
}

func (c *Canvas) mark(r image.Rectangle, k kind) {
	if c.marks != nil {
		*c.marks = append(*c.marks, mark{r, k})
	}
}

func kindText(st Style) kind {
	if st.Font == Inter || st.Font == InterBold {
		return kindInterText
	}
	return kindPixelText
}

// New makes an og canvas (800x480) filled with the canvas colour (white, or
// black when dark).
func New(dark bool) *Canvas { return NewSize(Width, Height, dark) }

// NewSize makes a w x h canvas, as New does. It panics when w or h is not
// above 0.
//
// Fonts, spacing and title bars keep their 800x480 sizes. With a title bar,
// [Canvas.FullView] has a layout box only when h is above 70, and
// [Canvas.Quadrant] in a [Canvas.Mashup2x2] cell only when h is 136 or more.
// The title and the instance of a full view must fit in w less 40 px. On a
// small canvas, use small styles and no title bar, as the example does.
func NewSize(w, h int, dark bool) *Canvas {
	if w <= 0 || h <= 0 {
		panic("screen: canvas size must be above 0")
	}
	c := &Canvas{image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.White, color.Black}), dark, image.Rectangle{}, nil}
	c.Fill(c.Bounds(), White, 0)
	return c
}

func (c *Canvas) set(x, y int, ink bool) {
	if p := (image.Point{x, y}); !p.In(c.Rect) || !c.clip.Empty() && !p.In(c.clip) {
		return
	}
	var v uint8
	if ink != c.Dark {
		v = 1
	}
	c.Pix[c.PixOffset(x, y)] = v
}

func (c *Canvas) ink(x, y int) bool {
	return (c.Pix[c.PixOffset(x, y)] == 1) != c.Dark
}

// Fill paints r with g. The tile starts at the top-left of r, as a CSS
// background starts at the element's padding box. radius rounds the corners.
func (c *Canvas) Fill(r image.Rectangle, g Gray, radius int) {
	c.paint(r, g, r.Min, r, radius)
}

func (c *Canvas) paint(area image.Rectangle, g Gray, origin image.Point, clip image.Rectangle, radius int) {
	c.mark(area, kindTile)
	vis := area.Intersect(clip).Intersect(c.Rect)
	if !c.clip.Empty() {
		vis = vis.Intersect(c.clip)
	}
	radius = min(radius, clip.Dx()/2, clip.Dy()/2)
	for y := vis.Min.Y; y < vis.Max.Y; y++ {
		x0, x1 := span(clip, radius, y)
		x0, x1 = max(x0, vis.Min.X), min(x1, vis.Max.X)
		for x := x0; x < x1; x++ {
			c.Pix[c.PixOffset(x, y)] = c.level(g.Ink(x-origin.X, y-origin.Y))
		}
	}
}

// span gives the x range [x0, x1) of row y that inRounded holds. It
// searches the left corner by halves and mirrors the result to the right.
func span(r image.Rectangle, radius, y int) (int, int) {
	if y < r.Min.Y || y >= r.Max.Y {
		return r.Min.X, r.Min.X
	}
	radius = min(radius, r.Dx()/2, r.Dy()/2)
	if radius <= 0 || y >= r.Min.Y+radius && y < r.Max.Y-radius {
		return r.Min.X, r.Max.X
	}
	i := sort.Search(radius, func(i int) bool { return inRounded(r, radius, r.Min.X+i, y) })
	return r.Min.X + i, r.Max.X - i
}

func (c *Canvas) level(ink bool) uint8 {
	if ink != c.Dark {
		return 1
	}
	return 0
}

func inRounded(r image.Rectangle, radius, x, y int) bool {
	if !(image.Point{x, y}.In(r)) {
		return false
	}
	radius = min(radius, r.Dx()/2, r.Dy()/2)
	if radius <= 0 {
		return true
	}
	cx, cy := 0, 0
	switch {
	case x < r.Min.X+radius:
		cx = r.Min.X + radius
	case x >= r.Max.X-radius:
		cx = r.Max.X - radius
	default:
		return true
	}
	switch {
	case y < r.Min.Y+radius:
		cy = r.Min.Y + radius
	case y >= r.Max.Y-radius:
		cy = r.Max.Y - radius
	default:
		return true
	}
	return coverage(x, y, cx, cy, radius, 0) >= 128
}

func coverage(x, y, cx, cy, rad, hole int) int {
	n := 0
	r2, h2 := (rad*32)*(rad*32), (hole*32)*(hole*32)
	for sy := range 16 {
		dy := (y*16+sy)*2 + 1 - cy*32
		for sx := range 16 {
			dx := (x*16+sx)*2 + 1 - cx*32
			if d := dx*dx + dy*dy; d <= r2 && (hole == 0 || d > h2) {
				n++
			}
		}
	}
	return n
}

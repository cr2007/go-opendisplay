// Package screen paints status screens as exact 1-bit pixels by the rules of
// the TRMNL framework v3.4.7 (profile "screen--og screen--1bit", 800x480).
// It needs no browser. Coordinates are device pixels, origin top-left.
package screen

import (
	"image"
	"image/color"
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

// tiles holds the 1-bit tile of each grey: one uint16 per row, bit 15 is x=0,
// a set bit is black. Source: $dither-tile-assets in
// config/_tokens_colors_generated.scss of the framework.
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

// Canvas is the 800x480 screen. Palette index 0 is white, 1 is black.
//
// Dark mode: the framework mirrors every token. At 1 bit the tile of the
// mirror token is the bit-invert of the tile (true for all 14 pairs), and the
// border levels and the text colours mirror the same way. So a dark canvas
// inverts each pixel that it paints.
type Canvas struct {
	*image.Paletted
	Dark bool

	clip  image.Rectangle // when not empty, paint only inside it (CSS overflow: hidden)
	marks *[]mark         // when not nil, records what was painted where (for the reference test)
}

// kind is the class of a painted area, for the reference test.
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
	if st.Font == Inter {
		return kindInterText
	}
	return kindPixelText
}

// New makes a canvas filled with the canvas colour (white, or black when
// dark).
func New(dark bool) *Canvas {
	c := &Canvas{image.NewPaletted(image.Rect(0, 0, Width, Height), color.Palette{color.White, color.Black}), dark, image.Rectangle{}, nil}
	c.Fill(c.Bounds(), White, 0)
	return c
}

// set paints one pixel black (ink) or white, in the light scheme.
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

// ink reads one pixel in the light scheme.
func (c *Canvas) ink(x, y int) bool {
	return (c.Pix[c.PixOffset(x, y)] == 1) != c.Dark
}

// Fill paints r with g. The tile starts at the top-left of r, as a CSS
// background starts at the element's padding box. radius rounds the corners.
func (c *Canvas) Fill(r image.Rectangle, g Gray, radius int) {
	c.paint(r, g, r.Min, r, radius)
}

// paint fills area with g, the tile starting at origin, clipped to the
// rectangle clip with its corners rounded by radius.
func (c *Canvas) paint(area image.Rectangle, g Gray, origin image.Point, clip image.Rectangle, radius int) {
	c.mark(area, kindTile)
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if inRounded(clip, radius, x, y) {
				c.set(x, y, g.Ink(x-origin.X, y-origin.Y))
			}
		}
	}
}

// inRounded tells if pixel (x, y) is in r with its corners rounded by
// radius. The browser antialiases the curve; the 1-bit rule keeps a pixel
// when the curve covers at least 50 percent of it. Coverage is counted on a
// 16x16 grid of sample points, in integers.
func inRounded(r image.Rectangle, radius, x, y int) bool {
	if !(image.Point{x, y}.In(r)) {
		return false
	}
	radius = min(radius, r.Dx()/2, r.Dy()/2)
	if radius <= 0 {
		return true
	}
	// Centre of the corner circle that is nearest to the pixel, if any.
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

// coverage counts the samples of pixel (x, y), of 256, that are inside the
// circle of radius rad around (cx, cy) and outside the circle of radius
// hole. Units: 1/32 px, so a sample centre is odd.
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

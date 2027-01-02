package dither

import (
	"image"
	"slices"

	"github.com/cr2007/go-opendisplay/internal/onepass"
	"github.com/cr2007/go-opendisplay/internal/par"
)

const bandRows = 16

type band struct {
	pix   []byte
	snap  []uint16
	lin   [][3]float64
	marks bool
}

type bander struct {
	img     image.Image
	rows    func() func(out *image.RGBA, y0, y1 int)
	rgb     []byte
	w, h    int
	threads int
	p       Palette
	o       Options
	anchors []anchor
	change  bool
	bands   []*band
	inked   []bool
	free    chan *band
	most    int
	out     []uint8
	whole   bool
	pix     []byte
	snap    []uint16
}

// newBander returns the maker of the bands of img. This thread reads an image of another
// type than RGBA, because its methods can need that.
func newBander(img image.Image, w, h int, p Palette, o Options) *bander {
	n := (h + bandRows - 1) / bandRows
	b := &bander{img: img, w: w, h: h, threads: par.Threads(int64(w) * int64(h)), p: p, o: o,
		bands: make([]*band, n), inked: make([]bool, n), free: make(chan *band, n), out: make([]uint8, w*h),
		whole: o.Mode == Dizzy || o.DBS != nil, most: w * min(h, bandRows)}
	if b.whole {
		b.pix, b.snap = make([]byte, 0, 3*w*h), make([]uint16, 0, w*h)
	}
	switch s := img.(type) {
	case *onepass.Picture:
		b.img = s.RGBA
		if s.Rows != nil {
			b.rows, b.threads = s.Rows, s.Threads
		}
	case *image.RGBA:
		_ = s.Pix[(h-1)*s.Stride:][:4*w]
	default:
		b.rgb = make([]byte, 3*w*h)
		toRGB(b.rgb, img, 0)
	}
	if o.Anchor {
		b.anchors = anchorMapping(p)
	}
	b.change = needsPreprocess(o) || b.anchors != nil
	return b
}

// maker returns the function of one thread that makes band i.
func (b *bander) maker() func(i int) {
	var rows func(out *image.RGBA, y0, y1 int)
	var part *image.RGBA
	if b.rows != nil {
		rows, part = b.rows(), image.NewRGBA(image.Rect(0, 0, b.w, b.most/b.w))
	}
	return func(i int) {
		y0, y1 := i*bandRows, min((i+1)*bandRows, b.h)
		c := b.space(b.w * (y1 - y0))
		// Step 1: Get the pixels, and mark the inks.
		switch {
		case rows != nil:
			rows(part, y0, y1)
			toRGB(c.pix, part, 0)
		case b.rgb != nil:
			copy(c.pix, b.rgb[3*b.w*y0:])
		default:
			toRGB(c.pix, b.img, y0)
		}
		if b.o.Snap {
			c.marks = snapMask(c.snap, c.pix, b.p)
			b.inked[i] = c.marks && !slices.Contains(c.snap, 0)
		}
		// Step 2: Preprocess the pixels for the options and the ink anchors.
		if b.change && !b.inked[i] {
			preprocess(c.pix, c.lin, b.p, b.o, b.anchors)
		}
		b.bands[i] = c
	}
}

// space returns a band of n pixels with no marks. It takes one that is free, or a new one.
func (b *bander) space(n int) *band {
	var c *band
	select {
	case c = <-b.free:
		if c.marks {
			clear(c.snap)
		}
	default:
		c = &band{pix: make([]byte, 3*b.most), snap: make([]uint16, b.most)}
		if b.change {
			c.lin = make([][3]float64, b.most)
		}
	}
	c.pix, c.snap, c.marks = c.pix[:3*n], c.snap[:n], false
	return c
}

// user returns the function that matches band i, from the first band to the last one. It
// copies the inks until the first band with another pixel.
func (b *bander) user() func(i int) {
	var match matchRows
	return func(i int) {
		c, out, marks := b.bands[i], b.out[i*bandRows*b.w:], []uint16(nil)
		if c.marks {
			marks = c.snap
		}
		if match == nil && !b.inked[i] {
			match = dispatch(b.w, b.p.srgb, b.o)
		}
		if match != nil {
			match(i*bandRows, out[:len(c.snap)], c.pix, marks)
		} else {
			for j, s := range marks {
				out[j] = uint8(s - 1)
			}
		}
		if b.whole {
			b.pix, b.snap = append(b.pix, c.pix...), append(b.snap, c.snap...)
		}
		b.free <- c
	}
}

// ditherRGB matches the pixels of img in bands of rows, from top to bottom. Other
// threads make the pixels of the next bands at the same time (ADR 9 item 8x).
func ditherRGB(img image.Image, w, h int, p Palette, o Options) []uint8 {
	b := newBander(img, w, h, p, o)
	par.Ahead(len(b.bands), b.threads, b.maker, b.user)
	onlyInks := !slices.Contains(b.inked, false)
	if onlyInks || !b.whole {
		return b.out
	}
	// Step 1: Do the work that needs the whole picture.
	if o.Mode == Dizzy {
		b.out = dizzyDither(b.pix, w, h, p.srgb, b.snap)
	}
	if o.DBS != nil {
		dbsRefine(b.pix, w, h, p.srgb, b.out, b.snap, *o.DBS)
	}
	return b.out
}

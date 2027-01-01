// Package onepass joins some steps of the packages imaging and dither for the root package.
package onepass

import "image"

// Picture is an image. When Rows is not nil, Pix is empty and the rows are still to do,
// by this count of Threads. Rows gives the function of one thread: it puts the rows y0
// to y1 into out.
type Picture struct {
	*image.RGBA
	Threads int
	Rows    func() func(out *image.RGBA, y0, y1 int)
}

// Fit gives imaging.Fit of imaging.Rotate of imaging.Normalize of img, and does not
// build the images between the steps. turn is a Rotation value. Package imaging sets it.
var Fit func(img image.Image, turn, w, h, mode int) (*image.RGBA, error)

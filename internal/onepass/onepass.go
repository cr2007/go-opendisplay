// Package onepass joins some steps of package imaging for the root package.
package onepass

import "image"

// Fit gives imaging.Fit of imaging.Rotate of imaging.Normalize of img, and does not
// build the images between the steps. turn is a Rotation value. Package imaging sets it.
var Fit func(img image.Image, turn, w, h, mode int) (*image.RGBA, error)

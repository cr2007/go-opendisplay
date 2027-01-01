// Package onepass joins two steps of package imaging for the root package.
package onepass

import "image"

// Fit gives imaging.Fit(imaging.Normalize(img), w, h, mode), and does not build the
// picture between the two steps. Package imaging sets it.
var Fit func(img image.Image, w, h, mode int) (*image.RGBA, error)

//go:build !amd64 || purego

package imaging

import "image"

// fastPass reports that there is no fast code for this processor.
func fastPass(_ *image.RGBA, _ picture, _ int, _, _ filter) bool { return false }

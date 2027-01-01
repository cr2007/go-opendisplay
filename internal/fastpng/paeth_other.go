//go:build !amd64 || purego

package fastpng

// paethPair undoes the Paeth filter of two rows, one after the other.
func paethPair(dst, up, row, next []byte, channels int, alpha uint32) {
	half := len(dst) / 2
	paeth(dst[:half], up, row, channels, alpha, 0)
	paeth(dst[half:], dst[:half], next, channels, alpha, 0)
}

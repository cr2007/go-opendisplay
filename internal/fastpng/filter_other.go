//go:build !amd64 || purego

package fastpng

// paethPair undoes the Paeth filter of two rows, one after the other.
func paethPair(dst, up, row, next []byte, channels int, alpha uint32) {
	half := len(dst) / 2
	paeth(dst[:half], up, row, channels, alpha, 0)
	paeth(dst[half:], dst[:half], next, channels, alpha, 0)
}

// undoRow undoes filter 1, 2 or 3 of a row.
func undoRow(dst, up, row []byte, filter, channels int, alpha uint32) {
	plainRow(dst, up, row, filter, channels, alpha)
}

// paethFour does nothing: only AVX2 undoes four rows at once.
func paethFour(pix, data []byte, size, channels int, alpha uint32) bool { return false }

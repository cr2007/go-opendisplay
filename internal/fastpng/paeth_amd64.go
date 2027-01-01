//go:build !purego

package fastpng

//go:noescape
func paethRows(dst, dst2, up, row, row2 *byte, pixels, channels int, alpha uint32)

// paethPair undoes the Paeth filter of two rows with SSE2, which each amd64
// processor has. Row 2 is one pixel behind row 1.
func paethPair(dst, up, row, next []byte, channels int, alpha uint32) {
	// Step 1: the first pixel of row 1
	half := len(dst) / 2
	one, two, pixels := dst[:half], dst[half:], half/pixel-1
	paeth(one[:pixel], up, row, channels, alpha, 0)
	// Step 2: the pixels that both rows can do together
	if pixels > 0 {
		last := channels*pixels + pixel - 1
		_, _, _ = up[half-1], row[last], next[last]
		paethRows(&one[0], &two[0], &up[0], &row[0], &next[0], pixels, channels, alpha)
	}
	// Step 3: the last pixel of row 2
	paeth(two, one, next, channels, alpha, pixels)
}

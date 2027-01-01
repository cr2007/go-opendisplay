//go:build !purego

package fastpng

//go:noescape
func paethRows(dst, dst2, up, row, row2 *byte, pixels, channels int, alpha uint32)

//go:noescape
func paethAVX2(dst, up, row *byte, stride, size, pixels, channels int, alpha uint32)

//go:noescape
func rowSSE2(dst, up, row *byte, pixels, filter, channels int, alpha uint32)

// undoRow undoes filter 1, 2 or 3 of a row with SSE2. It reads 4 bytes for each
// pixel.
func undoRow(dst, up, row []byte, filter, channels int, alpha uint32) {
	pixels := len(dst) / pixel
	_, _ = up[len(dst)-1], row[channels*(pixels-1)+pixel-1]
	rowSSE2(&dst[0], &up[0], &row[0], pixels, filter, channels, alpha)
}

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

// paethFour undoes the Paeth filter of rows 2 to 5 of pix, when the processor has
// AVX2 and the rows are long enough. Each row is two pixels behind the one above.
func paethFour(pix, data []byte, size, channels int, alpha uint32) bool {
	stride := len(pix) / 5
	pixels := stride / pixel
	if !hasAVX2 || pixels < 8 {
		return false
	}
	// Step 1: the first pixels: 7 in the first row, 1 in the last one
	for i := range 4 {
		paeth(pix[(i+1)*stride:][:pixel*(7-2*i)], pix[i*stride:], data[i*size+1:], channels, alpha, 0)
	}
	// Step 2: the pixels that all rows can do together, from pixel 7 of the first
	_ = data[4*size+slack-1]
	paethAVX2(&pix[stride+6*pixel], &pix[6*pixel], &data[1+6*channels], stride-2*pixel, size-2*channels, pixels-7, channels, alpha)
	// Step 3: the last pixels: none in the first row, 6 in the last one
	for i := range 4 {
		paeth(pix[(i+1)*stride:][:stride], pix[i*stride:], data[i*size+1:], channels, alpha, pixels-2*i)
	}
	return true
}

//go:build !amd64 || purego

package fastjpeg

// idct stores the samples of the block b in 8 rows of dst.
func idct(dst []byte, stride int, b *[64]int32) { plainIDCT(dst, stride, b) }

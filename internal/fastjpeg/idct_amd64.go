//go:build !purego

package fastjpeg

import "golang.org/x/sys/cpu"

var hasAVX2 = cpu.X86.HasAVX2

//go:noescape
func idctAVX2(dst *byte, stride int, b *[64]int32)

// idct stores the samples of the block b in 8 rows of dst.
func idct(dst []byte, stride int, b *[64]int32) {
	if !hasAVX2 {
		plainIDCT(dst, stride, b)
		return
	}
	dst = dst[:7*stride+8]
	idctAVX2(&dst[0], stride, b)
}

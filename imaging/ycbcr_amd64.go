//go:build !purego

package imaging

import "golang.org/x/sys/cpu"

var ycbcrWide = cpu.X86.HasAVX2

//go:noescape
func ycbcrAVX2(dst, y, cb, cr *byte, blocks, half int)

// ycbcrRow is ycbcrPixels, with AVX2 for each full block of 32 pixels.
func ycbcrRow(dst, y, cb, cr []byte) {
	blocks := len(y) / 32
	if !ycbcrWide || blocks == 0 {
		ycbcrPixels(dst, y, cb, cr)
		return
	}
	half := 0
	if len(cb) < len(y) {
		half = 1
	}
	n, c := 32*blocks, 32*blocks>>half
	d0, y0, cb0, cr0 := dst[:4*n], y[:n], cb[:c], cr[:c]
	ycbcrAVX2(&d0[0], &y0[0], &cb0[0], &cr0[0], blocks, half)
	ycbcrPixels(dst[4*n:], y[n:], cb[c:], cr[c:])
}

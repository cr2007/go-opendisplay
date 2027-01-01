//go:build !amd64 || purego

package imaging

// ycbcrRow is ycbcrPixels.
func ycbcrRow(dst, y, cb, cr []byte) { ycbcrPixels(dst, y, cb, cr) }

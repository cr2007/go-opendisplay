//go:build !amd64 || purego

package imaging

// packFast reports that there is no fast code for this processor.
func packFast(_, _ []byte, _ *[256]uint32, _ int) int { return 0 }

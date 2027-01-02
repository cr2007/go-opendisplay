//go:build !amd64 || purego

package fastpng

// adlerSums gives the two sums of Adler-32 for p.
func adlerSums(p *[adlerBlock]byte) (one, two uint64) { return plainSums(p) }

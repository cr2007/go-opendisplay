//go:build !purego

package fastpng

import "golang.org/x/sys/cpu"

var hasAVX2 = cpu.X86.HasAVX2

//go:noescape
func sumsAVX2(p *[adlerBlock]byte) (one, two uint64)

// adlerSums is plainSums with AVX2, when the processor has it.
func adlerSums(p *[adlerBlock]byte) (one, two uint64) {
	if !hasAVX2 {
		return plainSums(p)
	}
	return sumsAVX2(p)
}

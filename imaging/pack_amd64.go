//go:build !purego

package imaging

import "golang.org/x/sys/cpu"

var hasBMI2 = cpu.X86.HasAVX && cpu.X86.HasBMI2

//go:noescape
func packBMI2(dst, src *byte, order, codes *[16]byte, mask uint64, bpp, blocks int) uint64

// packFast packs the first pixels of row into line, 16 at a time, and gives their
// count. It gives 0 when the processor or an index above 15 does not allow it.
func packFast(line, row []byte, codes *[256]uint32, bpp int) int {
	n := len(row) / 16 * 16
	if !hasBMI2 || n == 0 {
		return 0
	}
	// Step 1: The first pixel of a byte has the high bits.
	var order, low [16]byte
	for i := range order {
		order[i], low[i] = byte(i^(8/bpp-1)), byte(codes[i])
	}
	_ = line[n/8*bpp+7]
	all := packBMI2(&line[0], &row[0], &order, &low, 0x0101010101010101*(1<<bpp-1), bpp, n/16)
	if all&0xf0f0f0f0f0f0f0f0 != 0 {
		return 0
	}
	return n
}

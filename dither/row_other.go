//go:build !amd64 || purego

package dither

var useAVX2 bool

// fastRow returns false: there is no fast row for this CPU.
func (d *diffuser) fastRow([]uint8, []float64, []float64, []uint16, bool) bool { return false }

// fastSums returns 0: there is no fast sum for this CPU.
func fastSums([]float64, []byte, []tapRow) int { return 0 }

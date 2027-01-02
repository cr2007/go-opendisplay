//go:build (!amd64 && !windows) || purego

package dither

var useAVX2 bool

// fastRow returns false: there is no fast row for this CPU.
func (d *diffuser) fastRow([]uint8, []float64, []float64, []uint16, bool) bool { return false }

// fastSums returns 0: there is no fast sum for this CPU.
func fastSums([]float64, []byte, []tapRow) int { return 0 }

type lanes struct{}

// newLanes returns nil: there are no lanes for this CPU.
func newLanes(int, [][3]uint8, []kernelTap, bool) *lanes { return nil }

// row returns false.
func (*lanes) row([]uint8, []byte, []uint16, []float64, int) bool { return false }

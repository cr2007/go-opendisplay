//go:build !purego

package fastpng

import "golang.org/x/sys/cpu"

var hasBMI2 = cpu.X86.HasBMI2

//go:noescape
func symbolsBMI2(d *decoder, out *byte) uint32

// symbols is plainSymbols with the shifts of BMI2, when the processor has them.
func (d *decoder) symbols() uint32 {
	if !hasBMI2 {
		return d.plainSymbols()
	}
	return symbolsBMI2(d, &d.out[:d.outLim+outPad][0])
}

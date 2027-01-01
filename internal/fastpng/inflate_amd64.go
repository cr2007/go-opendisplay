//go:build !purego

package fastpng

import "golang.org/x/sys/cpu"

var hasBMI2 = cpu.X86.HasBMI2

//go:noescape
func symbolsBMI2(r *reader, out *byte, w, outLim uint) (stop uint32, to uint)

// symbols is plainSymbols with the shifts of BMI2, when the processor has them.
func (d *decoder) symbols() (stop uint32) {
	if !hasBMI2 {
		return d.plainSymbols()
	}
	stop, d.w = symbolsBMI2(d.reader, &d.out[:d.outLim+outPad][0], d.w, d.outLim)
	return stop
}

//go:build !purego

package fastpng

import "golang.org/x/sys/cpu"

var hasBMI2 = cpu.X86.HasBMI2

//go:noescape
func symbolsBMI2(r *reader, out *byte, w, outLim uint) (stop uint32, to uint)

//go:noescape
func listBMI2(r *reader, b *block) uint32

//go:noescape
func copySSE2(b *block, list, out *byte, w, outLim uint) uint

// symbols is plainSymbols with the shifts of BMI2, when the processor has them.
func (d *decoder) symbols() (stop uint32) {
	if !hasBMI2 {
		return d.plainSymbols()
	}
	stop, d.w = symbolsBMI2(d.reader, &d.out[:d.outLim+outPad][0], d.w, d.outLim)
	return stop
}

// list is plainList with the shifts of BMI2, when the processor has them.
func (r *reader) list(b *block) uint32 {
	if !hasBMI2 {
		return r.plainList(b)
	}
	return listBMI2(r, b)
}

// copy writes literals and matches of b from w until out is full or the list is at its
// end. It gives the place after them, and 0 for a fault. Each amd64 processor has SSE2.
func (b *block) copy(out []byte, w, outLim uint) uint {
	return copySSE2(b, &b.list[0], &out[:outLim+outPad][0], w, outLim)
}

//go:build !amd64 || purego

package fastpng

import "encoding/binary"

// symbols reads literals and matches until out is full or the input is short.
func (d *decoder) symbols() uint32 { return d.plainSymbols() }

// list fills the list of b until it is full or the input is short.
func (r *reader) list(b *block) uint32 { return r.plainList(b) }

// copy writes literals and matches of b from w until out is full or the list is
// at its end. It gives the place after them, and 0 for a fault.
func (b *block) copy(out []byte, w, outLim uint) uint {
	for b.matAt > b.matches && w <= outLim {
		b.matAt -= 4
		v := uint(binary.LittleEndian.Uint32(b.list[b.matAt:]))
		run := v >> 24
		for i := uint(0); i < run; i += 16 {
			*(*[16]byte)(out[w+i:]) = *(*[16]byte)(b.list[b.litAt+i:])
		}
		w, b.litAt = w+run, b.litAt+run
		back := v & 0xffff
		if back > w {
			return 0
		}
		if back > 0 {
			w = match(out, w, back, v>>16&0xff+3)
		}
	}
	return w
}

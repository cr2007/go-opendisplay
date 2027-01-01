//go:build !amd64 || purego

package fastpng

// symbols reads literals and matches until out is full or the input is short.
func (d *decoder) symbols() uint32 { return d.plainSymbols() }

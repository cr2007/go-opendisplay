package fastpng

import "math/bits"

type codes struct {
	first [maxLen + 2]int
	lits  [maxLen + 1]int
	bits  [288]uint32
	entry [288]uint32
}

// table makes the table of a code from its code lengths. It gives false for a
// set of lengths that compress/flate refuses.
func (c *codes) table(t []uint32, width int, lens []uint8, values []uint32) bool {
	if !c.set(lens, values) {
		return false
	}
	c.fill(t, width)
	return true
}

// set sorts the symbols by code length and gives each one its code. It gives
// false when the codes do not fit together.
func (c *codes) set(lens []uint8, values []uint32) bool {
	// Step 1: the first place and the first code of each length
	var count, code [maxLen + 1]int
	for _, n := range lens {
		count[n&maxLen]++
	}
	at, next := 0, 0
	for n := 1; n <= maxLen; n++ {
		c.first[n], c.lits[n] = at, at
		code[n] = 2*next - at
		at += count[n]
		next = 2*next + count[n]
	}
	c.first[maxLen+1] = at
	one := at == 1 && count[1] == 1
	fits := at == 0 || one || next == 1<<maxLen
	if !fits {
		return false
	}
	// Step 2: the code and the table entry of each symbol
	places := c.first
	for s, n := range lens {
		if n == 0 {
			continue
		}
		i := places[n]
		places[n]++
		c.bits[i] = uint32(bits.Reverse16(uint16(code[n]+i)) >> (16 - n))
		c.entry[i] = values[s] + uint32(n)
		if values[s]&literals != 0 {
			c.lits[n] = i + 1
		} else {
			c.entry[i] += uint32(n) << 8
		}
	}
	return true
}

// fill makes a table of 1<<width entries and its second level for longer codes.
func (c *codes) fill(t []uint32, width int) {
	// Step 1: double the table and add the codes of each length
	t[0] = bad
	for n := 1; n <= width; n++ {
		size := 1 << (n - 1)
		copy(t[size:2*size], t[:size])
		for i := c.first[n]; i < c.first[n+1]; i++ {
			t[c.bits[i]] = c.entry[i]
		}
		c.pairs(t, n)
	}
	// Step 2: the second level
	room, last := 1<<(maxLen-width), ^uint32(0)
	at := 1<<width - room
	for n := width + 1; n <= maxLen; n++ {
		for i := c.first[n]; i < c.first[n+1]; i++ {
			if p := c.bits[i] & (1<<width - 1); p != last {
				last = p
				at += room
				t[p] = link | uint32(at)<<baseShift
			}
			for j := int(c.bits[i] >> width); j < room; j += 1 << (n - width) {
				t[at+j] = c.entry[i]
			}
		}
	}
}

// pairs adds the entries of two literals whose codes have n bits together.
func (c *codes) pairs(t []uint32, n int) {
	for k := 1; k < n; k++ {
		from, to := c.first[n-k], c.lits[n-k]
		if from == to {
			continue
		}
		second, entries := c.bits[from:to], c.entry[from:to]
		for a := c.first[k]; a < c.lits[k]; a++ {
			code, e := c.bits[a], c.entry[a]
			for i, s := range second {
				x := entries[i]
				t[code|s<<k] = e + x&0xff + x&0xff00<<8
			}
		}
	}
}

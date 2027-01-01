package imaging

import (
	"math/rand/v2"
	"testing"
)

// plainFind is find with no hash chains: it goes back through the window, and
// takes each position with the hash of i.
func plainFind(data []byte, i, prevLen int) (length, dist int) {
	hash := func(b []byte) uint32 {
		return (uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])) * 2654435761 >> (32 - hashBits)
	}
	limit, chain := min(maxMatch, len(data)-i), maxChain
	if prevLen >= goodMatch {
		chain = maxChain / 4
	}
	best := 0
	for j := i - 1; limit >= minMatch && j >= max(0, i-window) && chain > 0; j-- {
		if hash(data[j:]) != hash(data[i:]) {
			continue
		}
		chain--
		l := 0
		for l < limit && data[j+l] == data[i+l] {
			l++
		}
		if l > best {
			best, dist = l, i-j
			if l >= min(niceMatch, limit) {
				break
			}
		}
	}
	if best < minMatch || best <= prevLen {
		return 0, 0
	}
	return best, dist
}

func FuzzFind(f *testing.F) {
	for symbols := range uint8(6) {
		f.Add(uint64(symbols), uint16(1400), symbols, uint8(4))
		f.Add(uint64(symbols), uint16(900), symbols, uint8(60))
	}
	f.Add(uint64(9), uint16(3), uint8(0), uint8(0))
	f.Add(uint64(9), uint16(2000), uint8(255), uint8(12))
	f.Fuzz(func(t *testing.T, seed uint64, size uint16, symbols, run uint8) {
		r := rand.New(rand.NewPCG(seed, 3))
		// Step 1: Make data from new symbols and from copies of earlier bytes.
		var data []byte
		for len(data) < int(size%4096) {
			data = append(data, uint8(r.IntN(int(symbols)+1)))
			from := r.IntN(len(data))
			if r.IntN(3) == 0 {
				from = max(0, len(data)-window)
			}
			for k := range r.IntN(int(run) + 1) {
				data = append(data, data[from+k])
			}
		}
		// Step 2: Compare each search, and leave out some positions as lz77 does.
		m := newMatcher(data)
		m.link(margin, m.end)
		for i := 0; i < len(data); i += 1 + r.IntN(4)*r.IntN(9) {
			prevLen := max(0, r.IntN(2*lazyLimit)-lazyLimit)
			length, dist := m.find(margin+i, prevLen)
			wantLength, wantDist := plainFind(data, i, prevLen)
			if length != wantLength || dist != wantDist {
				t.Fatalf("find(%d, %d) of %d bytes gives length %d, distance %d, want %d, %d", i, prevLen, len(data), length, dist, wantLength, wantDist)
			}
		}
	})
}

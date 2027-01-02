package imaging

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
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
		// Step 3: Compare the tokens of some parts with the tokens of one part.
		want := lz77(data, 1)
		for parts := 2; parts < 6; parts++ {
			if got := lz77(data, parts); !slices.Equal(got, want) {
				t.Fatalf("%d parts of %d bytes give %d tokens, not the %d of one part", parts, len(data), len(got), len(want))
			}
		}
		// Step 4: Inflate the stream with compress/zlib.
		zr, err := zlib.NewReader(bytes.NewReader(Compress(data)))
		if err != nil {
			t.Fatal(err)
		}
		if back, err := io.ReadAll(zr); err != nil || !bytes.Equal(back, data) {
			t.Fatalf("the stream of %d bytes gives other data: %v", len(data), err)
		}
	})
}

// mixed gives data that needs some dynamic blocks, then stored blocks and then a
// dynamic block.
func mixed() []byte {
	r, data := rand.New(rand.NewPCG(5, 5)), make([]byte, 130000)
	for i := range data {
		symbols := 5
		if i > 40000 && i < 120000 {
			symbols = 256
		}
		data[i] = uint8(r.IntN(symbols))
	}
	return data
}

// TestCompressJoinsBlocks checks the stream of some blocks of each kind.
func TestCompressJoinsBlocks(t *testing.T) {
	data := mixed()
	z := Compress(data)
	zr, err := zlib.NewReader(bytes.NewReader(z))
	if err != nil {
		t.Fatal(err)
	}
	if back, err := io.ReadAll(zr); err != nil || !bytes.Equal(back, data) {
		t.Errorf("the stream gives other data: %v", err)
	}
	if got, want := fmt.Sprintf("%x", sha256.Sum256(z)), "dcf98e0dcd960cbd8bf2230b1dcd3a43350e645fab64ae2ae867cf84961f012c"; got != want {
		t.Errorf("the stream has the hash %s, want %s", got, want)
	}
}

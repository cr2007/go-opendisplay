package fastjpeg

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// TestIDCTMatchesPlain compares idct and flat with the plain code for random and
// extreme blocks, and sees a write outside the 8 samples of a row.
func TestIDCTMatchesPlain(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for i := range 30000 {
		// Step 1: Make a block: few or many coefficients, small, large or any 32 bits.
		var b [64]int32
		bits := 1 + r.IntN(32)
		for range 1 + r.IntN(1<<r.IntN(8)) {
			v := r.Int32() >> (32 - bits)
			if r.IntN(2) == 0 {
				v = -v - 1
			}
			b[r.IntN(64)] = v
		}
		// Step 2: Compare the samples, and the bytes between the rows.
		stride := 8 + r.IntN(9)
		got, want := bytes.Repeat([]byte{0xa5}, 8*stride), bytes.Repeat([]byte{0xa5}, 8*stride)
		in, plain := b, b
		plainIDCT(want, stride, &plain)
		idct(got, stride, &b)
		if !bytes.Equal(got, want) || b != plain {
			t.Fatalf("block %d %v: got\n%v, want\n%v", i, in, got, want)
		}
		// Step 3: Compare a block with only the first coefficient.
		b = [64]int32{in[0]}
		plainIDCT(want, stride, &b)
		flat(got, stride, in[0])
		if !bytes.Equal(got, want) {
			t.Fatalf("first coefficient %d: got\n%v, want\n%v", in[0], got, want)
		}
	}
}

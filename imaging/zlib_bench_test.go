package imaging

import (
	"math/rand/v2"
	"testing"
)

func BenchmarkCompress(b *testing.B) {
	data := make([]byte, 800*480/2)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range data {
		data[i] = 0x11
		if (i/400)%3 == 0 {
			data[i] = byte(r.Uint32()) & 0x33
		}
	}
	for b.Loop() {
		Compress(data)
	}
}

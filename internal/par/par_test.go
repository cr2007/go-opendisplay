package par

import (
	"runtime"
	"slices"
	"sync"
	"testing"
)

func TestForSplitsTheRangeIntoChunks(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(3))
	for n := range 11 {
		var mu sync.Mutex
		var chunks [][2]int
		For(n, func(lo, hi int) {
			mu.Lock()
			defer mu.Unlock()
			chunks = append(chunks, [2]int{lo, hi})
		})
		slices.SortFunc(chunks, func(a, b [2]int) int { return a[0] - b[0] })
		next := 0
		for _, c := range chunks {
			if c[0] != next || c[1] < c[0] {
				t.Fatalf("n %d: chunks %v", n, chunks)
			}
			next = c[1]
		}
		if next != n || len(chunks) != max(1, min(n, 3)) {
			t.Fatalf("n %d: chunks %v", n, chunks)
		}
	}
}

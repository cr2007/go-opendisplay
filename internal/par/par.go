// Package par runs independent loop chunks on several goroutines.
package par

import (
	"runtime"
	"sync"
)

// For splits [0, n) into contiguous chunks and runs f on each chunk in its own
// goroutine. Callers use it only for work where each output value is computed in the same
// order as in a serial loop, so the result does not depend on the thread count.
func For(n int, f func(lo, hi int)) {
	workers := min(runtime.GOMAXPROCS(0), n)
	if workers <= 1 {
		f(0, n)
		return
	}
	var wg sync.WaitGroup
	for i := range workers {
		lo, hi := i*n/workers, (i+1)*n/workers
		wg.Go(func() { f(lo, hi) })
	}
	wg.Wait()
}

// Package par runs the chunks of a loop, or two steps of a pipeline, on several goroutines.
package par

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// For splits [0, n) into contiguous chunks and runs f on each chunk in its own
// goroutine. Callers use it only for work where each output value is computed in the same
// order as in a serial loop, so the result does not depend on the thread count.
func For(n int, f func(lo, hi int)) {
	workers := min( runtime.GOMAXPROCS(0), n)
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

// Threads gives how many threads share the work on this count of pixels: one for a
// small picture, else 4 at most.
func Threads(pixels int64) int {
	if pixels < 1<<15 {
		return 1
	}
	return min(runtime.GOMAXPROCS(0), 4)
}

// Ahead runs make(i) and then use(i) for each i below n. This thread runs each use, in
// order, and the other threads run make ahead of it. maker and user give the functions
// of one thread. No thread stays after the call, also when a function here panics.
func Ahead(n, threads int, maker, user func() func(i int)) {
	ready := make([]chan struct{}, n)
	for i := range ready {
		ready[i] = make(chan struct{})
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	defer wg.Wait()
	defer next.Store(int64(n))
	take := func(make func(i int), count int) bool {
		end := int(next.Add(int64(count)))
		for i := end - count; i < min(end, n); i++ {
			make(i)
			close(ready[i])
		}
		return end < n
	}
	// Step 1: Each other thread takes 2 pieces, and then 4 at a time.
	for range min(threads, n) - 1 {
		wg.Go(func() {
			for make, count := maker(), 2; take(make, count); count = 4 {
			}
		})
	}
	// Step 2: Use the pieces in order. Make another one when the next is not ready.
	make, use := maker(), user()
	for i := range n {
		for !closed(ready[i]) && take(make, 1) {
		}
		<-ready[i]
		use(i)
	}
}

// closed reports whether c is closed.
func closed(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

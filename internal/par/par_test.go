package par

import (
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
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

// TestAheadKeepsTheOrder gives each piece and each start of a thread a random time in a
// bubble, so the pieces end in many orders. In some runs one use panics.
func TestAheadKeepsTheOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rand.New(rand.NewPCG(1, 2))
		for run := range 3000 {
			n, threads, stop := r.IntN(40), 1+r.IntN(5), -1
			if n > 0 && run%3 == 0 {
				stop = r.IntN(n)
			}
			times := make([]time.Duration, 2*n+threads)
			for i := range times {
				times[i] = time.Duration(r.IntN(4) * r.IntN(100))
			}
			var busy, started, late atomic.Int32
			var stopped atomic.Bool
			made, used := make([]int, n), 0
			work := func(d time.Duration) {
				if b := int(busy.Add(1)); b > threads {
					t.Errorf("run %d: %d threads work, want %d at most", run, b, threads)
				}
				time.Sleep(d)
				busy.Add(-1)
			}
			maker := func() func(i int) {
				work(times[2*n+int(started.Add(1))-1])
				return func(i int) {
					if stopped.Load() {
						late.Add(1)
					}
					work(times[i])
					made[i]++
				}
			}
			user := func() func(i int) {
				return func(i int) {
					if i != used || made[i] != 1 {
						t.Fatalf("run %d: use of piece %d after %d others, made %d times", run, i, used, made[i])
					}
					work(times[n+i])
					used++
					if i == stop {
						stopped.Store(true)
						panic("stop")
					}
				}
			}
			func() {
				defer func() {
					if (recover() != nil) != (stop >= 0) {
						t.Fatalf("run %d: the panic of the use did not come back", run)
					}
				}()
				Ahead(n, threads, maker, user)
			}()
			if stop < 0 && used != n {
				t.Fatalf("run %d: %d of %d pieces used", run, used, n)
			}
			if b := busy.Load(); b != 0 {
				t.Fatalf("run %d: %d threads work after the call", run, b)
			}
			if l := int(late.Load()); l > 3*(threads-1) {
				t.Fatalf("run %d: %d pieces made after the panic", run, l)
			}
		}
	})
}

func TestThreadsOfASmallPicture(t *testing.T) {
	if n := Threads(100); n != 1 {
		t.Fatalf("%d threads for 100 pixels, want 1", n)
	}
}

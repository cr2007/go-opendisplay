package ble

import (
	"sync"
	"time"
)

const stopPause = 10 * time.Millisecond

// stopper gives the stop of one scan. stop calls stopScan again after stopPause
// until it succeeds or the scan ended. end says that the scan ended: it waits
// for a running stopScan, and no later one runs.
func stopper(stopScan func() error) (stop, end func()) {
	var mu sync.Mutex
	var done bool
	try := func() bool {
		mu.Lock()
		defer mu.Unlock()
		done = done || stopScan() == nil
		return done
	}
	stop = func() {
		for !try() {
			time.Sleep(stopPause)
		}
	}
	end = func() {
		mu.Lock()
		defer mu.Unlock()
		done = true
	}
	return stop, end
}

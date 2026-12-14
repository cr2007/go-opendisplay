package main

import (
	"errors"
	"os"
	"sync"

	"github.com/cr2007/go-opendisplay/devicelock"
)

var errDeviceBusy = errors.New("another program on this computer uses the display: it holds the device lock. Stop it, then try again")

var deviceLock struct {
	sync.Mutex
	release func()
}

// holdDeviceLock takes the lock file path until the process ends. A parent
// that holds it for this process, such as flock(1), counts as held. It fails
// with [errDeviceBusy] only; a lock file that cannot be made gives no lock.
func holdDeviceLock(path string) error {
	deviceLock.Lock()
	defer deviceLock.Unlock()
	if deviceLock.release != nil || path == "" || inherited(path) {
		return nil
	}
	release, err := devicelock.Try(path)
	if errors.Is(err, devicelock.ErrBusy) {
		return errDeviceBusy
	}
	deviceLock.release = release
	return nil
}

// inherited reports whether an open file of this process is path, as when
// flock(1) runs this program with the lock held.
func inherited(path string) bool {
	want, err := os.Stat(path)
	if err != nil {
		return false
	}
	fds, err := os.ReadDir("/dev/fd")
	if err != nil {
		return false
	}
	for _, e := range fds {
		if fi, err := os.Stat("/dev/fd/" + e.Name()); err == nil && os.SameFile(fi, want) {
			return true
		}
	}
	return false
}

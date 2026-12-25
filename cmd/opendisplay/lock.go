package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/cr2007/go-opendisplay/devicelock"
)

var errDeviceBusy = errors.New("another program on this computer uses the display: it holds the device lock. Stop it, then try again")

var servedDisplay string

type serveHoldsError string

// Error names the display that serve holds.
func (e serveHoldsError) Error() string {
	return "serve holds " + string(e) + "; stop it to reach another display"
}

// Unwrap gives errDeviceBusy.
func (serveHoldsError) Unwrap() error { return errDeviceBusy }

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
	noLockNeeded := deviceLock.release != nil || path == "" || inherited(path)
	if noLockNeeded {
		return nil
	}
	release, err := devicelock.Try(path)
	if errors.Is(err, devicelock.ErrBusy) {
		return errDeviceBusy
	}
	deviceLock.release = release
	return nil
}

// freeDeviceLock lets another program take the display before this process ends.
func freeDeviceLock() {
	deviceLock.Lock()
	defer deviceLock.Unlock()
	if deviceLock.release != nil {
		deviceLock.release()
	}
	deviceLock.release = nil
}

// inherited reports whether this process or a parent has the file path open,
// as flock(1) has while it runs this program. It reads /proc, so it is false
// on a system without it.
func inherited(path string) bool {
	want, err := os.Stat(path)
	if err != nil {
		return false
	}
	for pid := os.Getpid(); pid > 1; pid = parent(pid) {
		dir := fmt.Sprintf("/proc/%d/fd/", pid)
		fds, _ := os.ReadDir(dir)
		for _, e := range fds {
			if fi, err := os.Stat(dir + e.Name()); err == nil && os.SameFile(fi, want) {
				return true
			}
		}
	}
	return false
}

// parent gives the parent process of pid from /proc, or 0 when it cannot.
func parent(pid int) int {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	if len(f) < 2 {
		return 0
	}
	ppid, _ := strconv.Atoi(f[1])
	return ppid
}

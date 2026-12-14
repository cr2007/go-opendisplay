// Package devicelock holds the lock file that programs on one computer share,
// so that only one of them talks to an OpenDisplay display at a time. Two
// programs on one Bluetooth link read each other's replies.
package devicelock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// ErrBusy means that another holder has the lock.
var ErrBusy = errors.New("devicelock: another program holds the device lock")

// Try takes an exclusive lock on path with no wait, and makes its folder. The
// file stays on disk. Call release to unlock; a second call does nothing. It
// fails with [ErrBusy] while another holder has the lock.
func Try(path string) (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return tryLock(path)
}

// Path gives the shared lock file: in $XDG_RUNTIME_DIR, or /run/user/UID, on
// Linux, and in the temp folder on macOS. It is empty on Windows: no lock.
func Path() string {
	switch runtime.GOOS {
	case "windows":
		return ""
	case "darwin":
		return filepath.Join(os.TempDir(), "opendisplay-device.lock")
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return filepath.Join(dir, "opendisplay-device.lock")
}

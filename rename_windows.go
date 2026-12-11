package opendisplay

import (
	"errors"
	"os"
	"syscall"
	"time"
)

const errSharingViolation syscall.Errno = 32

// replaceFile renames from to to. It tries again for up to 2 s while another
// handle holds to open (access denied or sharing violation).
func replaceFile(from, to string) error {
	err := os.Rename(from, to)
	for wait, start := time.Millisecond, time.Now(); err != nil && busy(err) && time.Since(start) < 2*time.Second; wait *= 2 {
		time.Sleep(wait)
		err = os.Rename(from, to)
	}
	return err
}

// busy reports a rename error that ends when the other handle closes.
func busy(err error) bool {
	var e syscall.Errno
	return errors.As(err, &e) && (e == syscall.ERROR_ACCESS_DENIED || e == errSharingViolation)
}

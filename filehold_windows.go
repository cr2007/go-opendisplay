package opendisplay

import (
	"errors"
	"syscall"
)

const errSharingViolation syscall.Errno = 32

// fileHeld reports an error that ends when another program closes its handle
// of the file.
func fileHeld(err error) bool {
	var e syscall.Errno
	return errors.As(err, &e) && (e == syscall.ERROR_ACCESS_DENIED || e == errSharingViolation)
}

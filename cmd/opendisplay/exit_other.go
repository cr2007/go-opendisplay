//go:build !unix

package main

import (
	"errors"
	"os"
	"syscall"
)

// exit ends the process with code. This system cannot end by a signal.
func exit(code int) { os.Exit(code) }

const (
	errorBrokenPipe = syscall.Errno(109)
	errorNoData     = syscall.Errno(232)
)

// isClosedPipe reports whether err is a write to a pipe whose reader ended.
func isClosedPipe(err error) bool {
	return errors.Is(err, errorBrokenPipe) || errors.Is(err, errorNoData)
}

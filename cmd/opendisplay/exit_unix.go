//go:build unix

package main

import (
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// exit ends the process with code. For 143 it ends by SIGTERM, so that the
// parent sees the signal. PID 1 cannot do that and exits (ADR 12 item 23).
func exit(code int) {
	bySignal := code == 143 && os.Getpid() != 1
	if bySignal {
		signal.Reset(syscall.SIGTERM)
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		time.Sleep(time.Second)
	}
	os.Exit(code)
}

// isClosedPipe reports whether err is a write to a pipe whose reader ended.
func isClosedPipe(err error) bool { return errors.Is(err, syscall.EPIPE) }

//go:build !unix

package main

import "os"

// exit ends the process with code. This system cannot end by a signal.
func exit(code int) { os.Exit(code) }

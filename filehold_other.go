//go:build !windows

package opendisplay

// fileHeld is false: only Windows refuses a file that another program holds.
func fileHeld(error) bool { return false }

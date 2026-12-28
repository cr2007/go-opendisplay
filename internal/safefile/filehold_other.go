//go:build !windows

package safefile

// fileHeld is false: only Windows refuses a file that another program holds.
func fileHeld(error) bool { return false }

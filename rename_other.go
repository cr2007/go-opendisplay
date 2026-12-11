//go:build !windows

package opendisplay

import "os"

// replaceFile renames from to to.
func replaceFile(from, to string) error { return os.Rename(from, to) }

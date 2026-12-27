//go:build !unix

package opendisplay

import "github.com/cr2007/go-opendisplay/internal/safefile"

// readStaged reads the staged key file of path.
func readStaged(path string) ([]byte, error) { return safefile.Read(path + ".new") }

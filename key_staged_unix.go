//go:build unix

package opendisplay

import (
	"errors"
	"io"
	"os"
	"syscall"

	"github.com/cr2007/go-opendisplay/internal/safefile"
)

// readStaged reads the staged key file path. It refuses a file that another user
// can have made: a link, a pipe, or a file of another owner or open to others.
func readStaged(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.EMLINK) {
		return nil, errStagedNotPrivate
	}
	if err != nil {
		return nil, safefile.Bare(err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, safefile.Bare(err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	private := ok && fi.Mode().IsRegular() && fi.Mode().Perm()&0o077 == 0 && int(st.Uid) == os.Geteuid()
	if !private {
		return nil, errStagedNotPrivate
	}
	return io.ReadAll(io.LimitReader(f, 64))
}

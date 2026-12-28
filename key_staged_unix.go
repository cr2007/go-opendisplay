//go:build unix

package opendisplay

import (
	"errors"
	"io"
	"os"
	"syscall"

	"github.com/cr2007/go-opendisplay/internal/safefile"
)

// readStaged reads the staged key file of path. It refuses a file that another user
// can have made: a link, a pipe, or a file that others control more than path itself.
func readStaged(path string) ([]byte, error) {
	f, err := os.OpenFile(path+".new", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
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
	owner, mode := keyAccess(fi)
	fileOwner, fileMode := os.Geteuid(), os.FileMode(0o600)
	if fi, err := os.Stat(path); err == nil {
		fileOwner, fileMode = keyAccess(fi)
	}
	trusted := fi.Mode().IsRegular() && asPrivate(owner, mode, fileOwner, fileMode, os.Geteuid())
	if !trusted {
		return nil, errStagedNotPrivate
	}
	return io.ReadAll(io.LimitReader(f, 64))
}

// keyAccess gives the owner of a file (-1 when not known) and its mode bits.
func keyAccess(fi os.FileInfo) (owner int, mode os.FileMode) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), fi.Mode().Perm()
	}
	return -1, fi.Mode().Perm()
}

// asPrivate reports whether a staged key file is as private as the key file: its owner is the
// user or the owner of the key file, and it gives others no access that the key file does not give.
func asPrivate(owner int, mode os.FileMode, fileOwner int, fileMode os.FileMode, user int) bool {
	ownerOK := owner >= 0 && (owner == user || owner == fileOwner)
	return ownerOK && mode&0o077&^fileMode == 0
}

//go:build unix

package main

import (
	"fmt"
	"net"
	"os"
	"syscall"
)

// listenPrivate listens on a Unix socket at path that only its owner can use.
func listenPrivate(path string) (net.Listener, error) {
	old := syscall.Umask(0o177)
	defer syscall.Umask(old)
	return net.Listen("unix", path)
}

// umask gives the umask of this process.
func umask() *int {
	m := syscall.Umask(0o077)
	syscall.Umask(m)
	return &m
}

// setUmask sets the umask m of a caller and gives a function that sets the old
// one again. It does nothing for nil, from a caller that sends no umask.
func setUmask(m *int) (restore func()) {
	if m == nil {
		return func() {}
	}
	old := syscall.Umask(*m & 0o777)
	return func() { syscall.Umask(old) }
}

// ownSocket reports whether the current user owns the file at path. A symlink is not followed.
func ownSocket(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

// privateDir checks that d is a folder, not a link, of this user, that no other user can open.
func privateDir(d string) error {
	fi, err := os.Lstat(d)
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	notPrivate := !fi.IsDir() || !ok || int(st.Uid) != os.Getuid() || fi.Mode().Perm()&0o077 != 0
	if notPrivate {
		return fmt.Errorf("%s is not a private folder of this user (mode 0700)", d)
	}
	return nil
}

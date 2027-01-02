// Package safefile writes the small files that must survive a stop, a power
// loss or a full disk: the device keys, the frame state and the config files.
package safefile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

var (
	link  = os.Link
	fsync = (*os.File).Sync
)

// Read reads the file at path. On Windows it waits up to 2 s for a program
// that holds the file.
func Read(path string) (b []byte, err error) {
	err = untilFree(fileHeld, func() error {
		b, err = os.ReadFile(path)
		return err
	})
	return b, err
}

// Write puts b in the file at path, with mode 0600. After a stop or a power
// loss, path holds the old data or all of b. The error names path.
func Write(path string, b []byte) error {
	return put(path, b, os.Rename)
}

// Replace is Write for a file that exists. It keeps the mode of that file, and
// it fails when the user cannot write to it.
func Replace(path string, b []byte) error {
	old, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	fi, err := old.Stat()
	if err = errors.Join(err, old.Close()); err != nil {
		return err
	}
	return put(path, b, func(temp, path string) error {
		if err := os.Chmod(temp, fi.Mode().Perm()); err != nil {
			return err
		}
		return os.Rename(temp, path)
	})
}

// Create is Write for a new file: when path exists, it changes nothing and
// fails with [fs.ErrExist].
func Create(path string, b []byte) error {
	return put(path, b, func(temp, path string) error {
		err := link(temp, path)
		if err == nil || errors.Is(err, fs.ErrExist) {
			return err
		}
		return reserve(temp, path)
	})
}

// reserve is link and remove for a file system with no hard links, such as
// FAT. A stop between its steps leaves an empty file at path, never a part.
func reserve(temp, path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err = f.Close(); err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

// put writes b to a temporary file next to path. Then place gives it the name
// path. It syncs the data before that and the folder after it.
func put(path string, b []byte, place func(temp, path string) error) error {
	fail := func(err error) error { return &os.PathError{Op: "write", Path: path, Err: Bare(err)} }
	// Step 1: write and sync the temporary file
	f, err := os.CreateTemp(filepath.Dir(path), ".opendisplay-*")
	if err != nil {
		return fail(err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	_, err = f.Write(b)
	if err == nil {
		err = fsync(f)
	}
	if err == nil {
		_, err = f.Stat()
	}
	// Step 2: give it its name and sync the folder
	if err == nil {
		err = untilFree(fileHeld, func() error { return place(f.Name(), path) })
	}
	if err != nil {
		return fail(err)
	}
	if err := syncDir(filepath.Dir(path)); err != nil {
		return fail(fmt.Errorf("the file is there, but a power loss can undo it: %w", Bare(err)))
	}
	return nil
}

// syncDir writes the entries of dir to disk, so that a change in it stays after
// a power loss. It is no error when the system cannot do this for the folder.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if errors.Is(err, fs.ErrPermission) {
		return nil
	}
	if err != nil {
		return err
	}
	defer d.Close()
	if err = fsync(d); errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) {
		return nil
	}
	return err
}

// untilFree calls f again while it fails with an error that held reports, for
// about 2 s. It gives the last error of f.
func untilFree(held func(error) bool, f func() error) error {
	err := f()
	for wait, start := time.Millisecond, time.Now(); err != nil && held(err) && time.Since(start) < 2*time.Second; wait *= 2 {
		time.Sleep(wait)
		err = f()
	}
	return err
}

// Bare removes the path from an [os.PathError] or [os.LinkError], for an error
// text that must not name the file.
func Bare(err error) error {
	if pe, ok := errors.AsType[*os.PathError](err); ok {
		return pe.Err
	}
	if le, ok := errors.AsType[*os.LinkError](err); ok {
		return le.Err
	}
	return err
}

// MkdirAll makes the folder dir and each parent that is missing, with mode 0700.
// After a power loss they are still there.
func MkdirAll(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	parent := filepath.Dir(dir)
	if parent != dir {
		if err := MkdirAll(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return syncDir(parent)
}

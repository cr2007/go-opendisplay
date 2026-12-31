package safefile

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

type entry struct {
	name string
	fi   os.FileInfo
}

type disk struct {
	folders map[string][]entry
	files   []entry
}

// sync records what the sync of f makes safe: the entries of a folder, or the
// data of a file (as the name of its entry).
func (d *disk) sync(t *testing.T, f *os.File) {
	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if !fi.IsDir() {
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		d.files = append(d.files, entry{string(b), fi})
		return
	}
	d.folders[f.Name()] = nil
	list, err := os.ReadDir(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if fi, err := e.Info(); err == nil {
			d.folders[f.Name()] = append(d.folders[f.Name()], entry{e.Name(), fi})
		}
	}
}

// read gives the data of path after a power loss that keeps only what a sync
// made safe: "none" for no entry and "torn" for data with no sync.
func (d *disk) read(root, path string) string {
	dir := filepath.Dir(path)
	if dir != root && d.read(root, dir) == "none" {
		return "none"
	}
	for _, e := range d.folders[dir] {
		if e.name != filepath.Base(path) {
			continue
		}
		for _, f := range d.files {
			if os.SameFile(f.fi, e.fi) {
				return f.name
			}
		}
		return "torn"
	}
	return "none"
}

// power gives a disk that records each sync until the test ends, and calls at
// before each one. The sync of a folder fails with folderErr.
func power(t *testing.T, folderErr error, at func()) *disk {
	d := &disk{folders: map[string][]entry{}}
	real := fsync
	fsync = func(f *os.File) error {
		at()
		fi, err := f.Stat()
		refuse := err == nil && fi.IsDir() && folderErr != nil
		if refuse {
			return folderErr
		}
		d.sync(t, f)
		return real(f)
	}
	t.Cleanup(func() { fsync = real })
	return d
}

func onlyFile(t *testing.T, dir, name string) {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if e.Name() != name {
			t.Errorf("%s stays in the folder", e.Name())
		}
	}
}

func TestNoStopLosesOrCutsAFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no folder sync")
	}
	noLink := func(string, string) error { return syscall.EPERM }
	for _, c := range []struct {
		name string
		old  bool
		link func(string, string) error
		do   func(string, []byte) error
	}{
		{"write a new file", false, os.Link, Write},
		{"write over a file", true, os.Link, Write},
		{"create", false, os.Link, Create},
		{"create with no hard links", false, noLink, Create},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			path, want, check := filepath.Join(root, "file"), "none", func() {}
			link = c.link
			t.Cleanup(func() { link = os.Link })
			d := power(t, nil, func() { check() })
			if c.old {
				want = "old data"
				if err := Write(path, []byte(want)); err != nil {
					t.Fatal(err)
				}
			}
			check = func() {
				live := "none"
				if b, err := os.ReadFile(path); err == nil {
					live = string(b)
				}
				for stop, got := range map[string]string{"a kill": live, "a power loss": d.read(root, path)} {
					if got != want && got != "new data" {
						t.Errorf("%s leaves %q, want %q or the new data", stop, got, want)
					}
				}
			}
			if err := c.do(path, []byte("new data")); err != nil {
				t.Fatal(err)
			}
			if got := d.read(root, path); got != "new data" {
				t.Errorf("a power loss after the end leaves %q", got)
			}
			fi, err := os.Stat(path)
			if err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("mode %v, %v; want 0600", fi, err)
			}
			onlyFile(t, root, "file")
		})
	}
}

func TestCreateKeepsAFileThatExists(t *testing.T) {
	for _, l := range []func(string, string) error{os.Link, func(string, string) error { return syscall.EPERM }} {
		link = l
		t.Cleanup(func() { link = os.Link })
		dir := t.TempDir()
		path := filepath.Join(dir, "file")
		if err := Create(path, []byte("one")); err != nil {
			t.Fatal(err)
		}
		if err := Create(path, []byte("two")); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("error %v, want that the file exists", err)
		}
		if b, err := os.ReadFile(path); string(b) != "one" {
			t.Fatalf("the file holds %q, %v; want the first data", b, err)
		}
		onlyFile(t, dir, "file")
	}
}

func TestFailedWriteKeepsTheOldFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := Write(path, []byte("old")); err != nil {
		t.Fatal(err)
	}
	real := fsync
	t.Cleanup(func() { fsync = real })
	for want, sync := range map[error]func(*os.File) error{
		syscall.ENOSPC: func(*os.File) error { return syscall.ENOSPC },
		os.ErrClosed:   (*os.File).Close,
	} {
		fsync = sync
		for name, do := range map[string]func() error{
			"write":   func() error { return Write(path, []byte("new")) },
			"create":  func() error { return Create(path+"2", []byte("new")) },
			"replace": func() error { return Replace(path, []byte("new")) },
		} {
			err := do()
			if !errors.Is(err, want) || strings.Contains(err.Error(), ".opendisplay-") {
				t.Errorf("%s: error %v, want %q and the name of the file", name, err, want)
			}
		}
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, []byte("old")) {
		t.Errorf("the file holds %q, want the old data", b)
	}
	onlyFile(t, dir, "file")
}

func TestFolderSync(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no folder sync")
	}
	for err, want := range map[error]bool{syscall.EINVAL: true, syscall.ENOTSUP: true, syscall.EIO: false} {
		power(t, err, func() {})
		got := Write(filepath.Join(t.TempDir(), "file"), []byte("x"))
		if (got == nil) != want {
			t.Errorf("a folder sync with %v gives %v", err, got)
		}
		if got != nil && !strings.Contains(got.Error(), "power loss can undo it") {
			t.Errorf("the error does not say that the file is there: %v", got)
		}
	}
}

func TestMkdirAllSurvivesAPowerLoss(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no folder sync")
	}
	root := t.TempDir()
	path := filepath.Join(root, "a", "b", "c", "file")
	d := power(t, nil, func() {})
	for range 2 {
		if err := MkdirAll(filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
	}
	if err := Write(path, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if got := d.read(root, path); got != "x" {
		t.Errorf("a power loss after the end leaves %q, want the file in its new folder", got)
	}
}

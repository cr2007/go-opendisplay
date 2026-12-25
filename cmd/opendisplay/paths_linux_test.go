package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/cr2007/go-opendisplay/devicelock"
)

// init keeps the tests out of the real runtime folder of the user.
func init() { runUserRoot = filepath.Join(os.TempDir(), "od-no-run-user") }

func setRunUserRoot(t *testing.T, root string) {
	t.Helper()
	old := runUserRoot
	t.Cleanup(func() { runUserRoot = old })
	runUserRoot = root
	t.Setenv("XDG_RUNTIME_DIR", "")
}

func TestSocketAndLockShareTheRuntimeFolder(t *testing.T) {
	setRunUserRoot(t, "/run/user")
	run := filepath.Dir(devicelock.Path())
	if _, err := os.Stat(run); err != nil {
		t.Skip("no runtime folder")
	}
	p, err := socketPath(false)
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Dir(p); got != run {
		t.Fatalf("socket in %s, lock in %s: a call with no XDG_RUNTIME_DIR misses serve and fails on its lock", got, run)
	}
}

func TestSocketPathRefusesAnOpenRuntimeFolder(t *testing.T) {
	root := t.TempDir()
	setRunUserRoot(t, root)
	run := filepath.Join(root, strconv.Itoa(os.Getuid()))
	if err := os.Mkdir(run, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(run, 0o755); err != nil {
		t.Fatal(err)
	}
	if p, err := socketPath(true); err == nil {
		t.Fatalf("socket %s: a runtime folder open to all was accepted", p)
	}
}

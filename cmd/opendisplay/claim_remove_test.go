package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRemoveKeyFileKeepsTheCause(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs Unix modes and a user that is not root")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "AABBCCDDEEFF.key")
	if err := os.WriteFile(path, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	err := removeKeyFile(path)
	if !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), path) {
		t.Errorf("removeKeyFile error %v; want the file name and a permission error", err)
	}
	if err := removeKeyFile(filepath.Join(dir, "none.key")); err != nil {
		t.Errorf("missing file: %v", err)
	}
}

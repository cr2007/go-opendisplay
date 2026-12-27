package opendisplay

import (
	"bytes"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// holdFile opens path so that no other handle can open it, for the time d.
func holdFile(t *testing.T, path string, d time.Duration) {
	t.Helper()
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(d, func() { _ = syscall.CloseHandle(h) })
}

func TestKeyFileHeldByAnotherProgram(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	key := bytes.Repeat([]byte{1}, 16)
	if err := SaveKey(path, key); err != nil {
		t.Fatal(err)
	}
	holdFile(t, path, 200*time.Millisecond)
	if got, err := LoadKey(path, ""); err != nil || !bytes.Equal(got, key) {
		t.Fatalf("read of a held key file: %x, %v", got, err)
	}
	holdFile(t, path, 200*time.Millisecond)
	if err := SaveKey(path, bytes.Repeat([]byte{2}, 16)); err != nil {
		t.Fatalf("write of a held key file: %v", err)
	}
}

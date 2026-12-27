package safefile

import (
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

func TestFileHeldByAnotherProgram(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := Write(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	holdFile(t, path, 200*time.Millisecond)
	if got, err := Read(path); err != nil || string(got) != "one" {
		t.Fatalf("read of a held file: %q, %v", got, err)
	}
	holdFile(t, path, 200*time.Millisecond)
	if err := Write(path, []byte("two")); err != nil {
		t.Fatalf("write of a held file: %v", err)
	}
}

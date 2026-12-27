package opendisplay

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestPromoteKeyNeverLeavesNoKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	if err := SaveKey(path, bytes.Repeat([]byte{1}, 16)); err != nil {
		t.Fatal(err)
	}
	var missing, held atomic.Int32
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			_, err := os.Stat(path)
			switch {
			case errors.Is(err, os.ErrNotExist):
				missing.Add(1)
			case err != nil && held.Add(1) == 1:
				t.Logf("the first other error of Stat: %v", err)
			}
		}
	}()
	for i := range 300 {
		if err := SaveKey(path+".new", bytes.Repeat([]byte{byte(i)}, 16)); err != nil {
			t.Fatal(err)
		}
		if err := PromoteKey(path); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	<-done
	if n := missing.Load(); n > 0 {
		t.Fatalf("the key file was missing %d times during a promote (%d other errors)", n, held.Load())
	}
	got, err := LoadKey(path, "")
	if err != nil || !bytes.Equal(got, bytes.Repeat([]byte{byte(299 % 256)}, 16)) {
		t.Fatalf("key after the promotes: %x, %v", got, err)
	}
	old, err := LoadKey(path+".old", "")
	if err != nil || !bytes.Equal(old, bytes.Repeat([]byte{byte(298 % 256)}, 16)) {
		t.Fatalf("old key: %x, %v", old, err)
	}
}

func TestPromoteKeyReplacesOldLink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AABBCCDDEEFF.key")
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path+".old"); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if err := SaveKey(path, bytes.Repeat([]byte{1}, 16)); err != nil {
		t.Fatal(err)
	}
	if err := SaveKey(path+".new", bytes.Repeat([]byte{2}, 16)); err != nil {
		t.Fatal(err)
	}
	if err := PromoteKey(path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(other); string(b) != "keep" {
		t.Fatalf("the link target changed to %q", b)
	}
	if fi, err := os.Lstat(path + ".old"); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("FILE.old is still a link: %v", err)
	}
}

func TestPromoteKeyRefusesBadStagedKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	key := bytes.Repeat([]byte{1}, 16)
	if err := SaveKey(path, key); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".new", []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if PromoteKey(path) == nil {
		t.Fatal("a bad staged key was promoted")
	}
	if got, err := LoadKey(path, ""); err != nil || !bytes.Equal(got, key) {
		t.Fatalf("key file after the refusal: %x, %v", got, err)
	}
}

func TestPromoteKeyWithNoKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	key := bytes.Repeat([]byte{3}, 16)
	if err := SaveKey(path+".new", key); err != nil {
		t.Fatal(err)
	}
	if err := PromoteKey(path); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadKey(path, ""); err != nil || !bytes.Equal(got, key) {
		t.Fatalf("key file: %x, %v", got, err)
	}
	for _, end := range []string{".old", ".new"} {
		if _, err := os.Lstat(path + end); !os.IsNotExist(err) {
			t.Fatalf("FILE%s is there after the promote of a first key: %v", end, err)
		}
	}
}

func TestPromoteKeyStopsWhenOldCannotBeKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	key := bytes.Repeat([]byte{1}, 16)
	if err := SaveKey(path, key); err != nil {
		t.Fatal(err)
	}
	if err := SaveKey(path+".new", bytes.Repeat([]byte{2}, 16)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".old", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path+".old", "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if PromoteKey(path) == nil {
		t.Fatal("promote went on without a copy of the old key")
	}
	if got, err := LoadKey(path, ""); err != nil || !bytes.Equal(got, key) {
		t.Fatalf("key file: %x, %v", got, err)
	}
	if _, err := LoadKey(path+".new", ""); err != nil {
		t.Fatalf("staged key lost: %v", err)
	}
}

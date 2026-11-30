package opendisplay

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLoadKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	const mac = "aa:bb:cc:dd:ee:ff"
	if k, err := LoadKey("", mac); k != nil || err != nil {
		t.Fatalf("missing default file: key %x, err %v; want no key", k, err)
	}
	missing := filepath.Join(home, "missing.key")
	if _, err := LoadKey(missing, mac); err == nil || strings.Contains(err.Error(), missing) {
		t.Fatalf("missing explicit file: err %v; want an error without the path", err)
	}
	def := KeyPath(mac)
	if filepath.Base(def) != "AABBCCDDEEFF.key" {
		t.Fatalf("default path %s", def)
	}
	if err := os.MkdirAll(filepath.Dir(def), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, []byte("000102030405060708090a0b0c0d0e0f\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	k, err := LoadKey("", mac)
	if err != nil || !bytes.Equal(k, []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}) {
		t.Fatalf("default file: key %x, err %v", k, err)
	}
	bad := filepath.Join(home, "bad.key")
	if err := os.WriteFile(bad, []byte("0011"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKey(bad, mac); err == nil {
		t.Fatal("short key accepted")
	}
}

// SaveKey makes the directory, writes mode 0600 and replaces a file at once.
func TestSaveKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "AABBCCDDEEFF.key")
	for _, key := range [][]byte{bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)} {
		if err := SaveKey(path, key); err != nil {
			t.Fatal(err)
		}
		if got, err := LoadKey(path, ""); err != nil || !bytes.Equal(got, key) {
			t.Fatalf("read back %x, %v", got, err)
		}
	}
	fi, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 { // Windows has no Unix mode bits
		t.Fatalf("mode %v, %v", fi.Mode(), err)
	}
	if ents, _ := os.ReadDir(filepath.Dir(path)); len(ents) != 1 {
		t.Fatalf("%d files, want no temp file left", len(ents))
	}
	if err := SaveKey(path, []byte{1}); err == nil {
		t.Fatal("a short key was saved")
	}
}

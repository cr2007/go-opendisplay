package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWritePrivateTightensExistingFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(file, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(file, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o, want 600", fi.Mode().Perm())
	}
}

func TestReadConfigFileRefusesZeroKey(t *testing.T) {
	js, err := os.ReadFile("../../config/testdata/full.export.json")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	good := filepath.Join(dir, "good.json")
	bad := filepath.Join(dir, "bad.json")
	zero := strings.Replace(string(js), "000102030405060708090a0b0c0d0e0f", "0x0102030405060708090a0b0c0d0e0f", 1)
	if zero == string(js) {
		t.Fatal("test key not found in the fixture")
	}
	if err := os.WriteFile(good, js, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte(zero), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readConfigFile(good); err != nil {
		t.Fatalf("good config: %v", err)
	}
	if _, err := readConfigFile(bad); err == nil {
		t.Fatal("config with a typo in the key (zero key) accepted")
	} else if !strings.Contains(err.Error(), "all-zero key") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestDecodeImageRejectsHugeSize(t *testing.T) {
	// A 13-byte GIF header that declares 65535x65535 pixels.
	gif := []byte{'G', 'I', 'F', '8', '9', 'a', 0xFF, 0xFF, 0xFF, 0xFF, 0, 0, 0}
	file := filepath.Join(t.TempDir(), "huge.gif")
	if err := os.WriteFile(file, gif, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeImage(file); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("got %v, want the pixel limit error", err)
	}
}

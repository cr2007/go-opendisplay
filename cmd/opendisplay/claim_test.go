package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
)

// Without a terminal, claim cannot ask for the code: it stops before the scan.
func TestClaimNeedsTerminal(t *testing.T) {
	code, _, errOut := runCLI(t, "claim")
	if code != 2 || !strings.Contains(errOut, "-code") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
}

// The rotation keeps the old key as .key.old and writes the new key in its place.
func TestRotateSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	oldKey, newKey := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)
	if err := opendisplay.SaveKey(path, oldKey); err != nil {
		t.Fatal(err)
	}
	if err := rotateSave(path)(newKey); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string][]byte{path: newKey, path + ".old": oldKey} {
		if got, err := opendisplay.LoadKey(p, ""); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %x, %v", filepath.Base(p), got, err)
		}
	}
	// Without a key file (the key came from elsewhere), it only writes the new key.
	other := filepath.Join(t.TempDir(), "k.key")
	if err := rotateSave(other)(newKey); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other + ".old"); !os.IsNotExist(err) {
		t.Fatalf("an .old file without an old key: %v", err)
	}
}

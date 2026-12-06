package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
)

func TestClaimNeedsTerminal(t *testing.T) {
	code, _, errOut := runCLI(t, "claim")
	if code != 2 || !strings.Contains(errOut, "-code") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
}

func TestRotateStageAndPromote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	oldKey, newKey := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)
	if err := opendisplay.SaveKey(path, oldKey); err != nil {
		t.Fatal(err)
	}
	if err := stageKey(path)(newKey); err != nil {
		t.Fatal(err)
	}
	if got, _ := opendisplay.LoadKey(path, ""); !bytes.Equal(got, oldKey) {
		t.Fatal("staging changed the key file")
	}
	if err := promoteKey(path); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string][]byte{path: newKey, path + ".old": oldKey} {
		if got, err := opendisplay.LoadKey(p, ""); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %x, %v", filepath.Base(p), got, err)
		}
	}
	if _, err := os.Stat(path + ".new"); !os.IsNotExist(err) {
		t.Fatalf("the .new file is still there: %v", err)
	}
}

func TestPromoteFailKeepsKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	key := bytes.Repeat([]byte{1}, 16)
	if err := opendisplay.SaveKey(path, key); err != nil {
		t.Fatal(err)
	}
	if err := promoteKey(path); err == nil {
		t.Fatal("promote with no staged key: no error")
	}
	if got, err := opendisplay.LoadKey(path, ""); err != nil || !bytes.Equal(got, key) {
		t.Fatalf("key file after a failed promote: %x, %v", got, err)
	}
}

func TestOpenTriesStagedKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	oldKey, newKey := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)
	if err := opendisplay.SaveKey(path, oldKey); err != nil {
		t.Fatal(err)
	}
	wrong := &opendisplay.Sec2Error{Sub: 2, Code: 7}
	open := func(k []byte) error {
		if bytes.Equal(k, newKey) {
			return nil
		}
		return wrong
	}
	if ok, err := tryStaged(path, wrong, open); ok || err != wrong {
		t.Fatalf("without .new: %v, %v", ok, err)
	}
	if err := stageKey(path)(newKey); err != nil {
		t.Fatal(err)
	}
	if ok, err := tryStaged(path, wrong, open); !ok || err != nil {
		t.Fatalf("with .new: %v, %v", ok, err)
	}
	if got, _ := opendisplay.LoadKey(path, ""); !bytes.Equal(got, newKey) {
		t.Fatal("the staged key was not promoted")
	}
	if ok, err := tryStaged(path, os.ErrClosed, open); ok || err != os.ErrClosed {
		t.Fatalf("other error: %v, %v", ok, err)
	}
}

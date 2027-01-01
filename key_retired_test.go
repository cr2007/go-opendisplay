package opendisplay

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRetiredStagedKeyOpensNoSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k")
	retired, claimed := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)
	if err := SaveKey(path+".new", retired); err != nil {
		t.Fatal(err)
	}
	if err := SaveClaimedKey(path, claimed); err != nil {
		t.Fatal(err)
	}
	if d, _, err := OpenKeyFile(sec2Fake(t, retired, secClaimed), path, ""); !isWrongKey(err) || d != nil {
		t.Errorf("a peer with the retired key: device %v, %v; want the wrong-key refusal", d != nil, err)
	}
	if got, _ := LoadKey(path, ""); !bytes.Equal(got, claimed) {
		t.Error("the retired key replaced the key of the claim")
	}
}

func TestClaimedKeyWaitsUntilTheStagedKeyIsGone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k")
	if err := os.MkdirAll(filepath.Join(path+".new", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	err := SaveClaimedKey(path, bytes.Repeat([]byte{2}, 16))
	if err == nil || strings.Contains(err.Error(), path) {
		t.Errorf("error %v; want one that does not name the file", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the key file is there beside an old staged key: %v", err)
	}
}

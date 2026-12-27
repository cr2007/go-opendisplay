package opendisplay

import (
	"bytes"
	"path/filepath"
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

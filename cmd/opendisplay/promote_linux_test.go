package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

func TestFailedPromoteDoesNotSayItWorked(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	path := filepath.Join(t.TempDir(), "display.key")
	oldKey, newKey := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)
	if err := s.Display.SetKey(newKey); err != nil {
		t.Fatal(err)
	}
	for file, key := range map[string][]byte{path: oldKey, path + ".new": newKey} {
		if err := opendisplay.SaveKey(file, key); err != nil {
			t.Fatal(err)
		}
	}
	blocker := filepath.Join(path+".old", "x")
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	cli := cliOn(t, s)
	code, out := output(t, cli("info", "-d", bluezsim.Address, "-key-file", path))
	told := code == 1 && strings.Contains(out, "with .new added") && !strings.Contains(out, "now holds it")
	if !told {
		t.Errorf("exit %d, want 1 and the place of the key\n%s", code, out)
	}
	for _, dir := range []string{blocker, path + ".old"} {
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
	}
	code, out = output(t, cli("info", "-d", bluezsim.Address, "-key-file", path))
	if code != 0 || !strings.Contains(out, "now holds it") {
		t.Errorf("exit %d, want 0 and the promoted key\n%s", code, out)
	}
}

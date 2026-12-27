package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
)

func TestUnclaimKeepsAFileOfTheUser(t *testing.T) {
	t.Setenv("OPENDISPLAY_KEY_FILE", "")
	path := filepath.Join(t.TempDir(), "shared.key")
	for _, d := range []*devFlags{{keyFile: path}, {}} {
		if err := os.WriteFile(path, []byte("k"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{path + ".new", path + ".old"} {
			if err := os.WriteFile(p, []byte("k"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		note, err := d.forgetKey(path)
		_, serr := os.Stat(path)
		named := d.keyFile != ""
		left, _ := filepath.Glob(path + ".*")
		if len(left) > 0 && !named {
			t.Errorf("unclaim left %d files with retired keys", len(left))
		}
		wrongForget := err != nil || (note != "") != named || (serr == nil) != named
		if wrongForget {
			t.Errorf("-key-file %q: note %q, error %v, file %v", d.keyFile, note, err, serr)
		}
	}
}

func TestRemoveKeyFileKeepsTheCause(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs Unix modes and a user that is not root")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "AABBCCDDEEFF.key")
	if err := os.WriteFile(path, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	err := removeKeyFile(path)
	if !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), path) {
		t.Errorf("removeKeyFile error %v; want the file name and a permission error", err)
	}
	if err := removeKeyFile(filepath.Join(dir, "none.key")); err != nil {
		t.Errorf("missing file: %v", err)
	}
}

func TestUnclaimAnUnclaimedDisplayNamesTheKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	var e bytes.Buffer
	stderr = &e
	t.Cleanup(func() { stderr = os.Stderr })
	code := report(unclaimError(opendisplay.ErrUnclaimed, path))
	noNextStep := code != 1 || !strings.Contains(e.String(), "already") || !strings.Contains(e.String(), path)
	if noNextStep {
		t.Fatalf("exit %d, stderr %q; want 1, the display already unclaimed and the key file to delete", code, e.String())
	}
	if err := unclaimError(opendisplay.ErrDisconnected, path); strings.Contains(strings.ToLower(err.Error()), "delete") {
		t.Errorf("a lost link gives %v; want no advice to delete the key file: the display can still use it", err)
	}
}

func TestLostUnclaimReplyTellsTheState(t *testing.T) {
	refused := &opendisplay.Sec2Error{Code: 0x05}
	if err := unclaimError(opendisplay.ErrTimeout, "k"); !strings.Contains(err.Error(), "can be unclaimed") || !errors.Is(err, opendisplay.ErrTimeout) {
		t.Errorf("lost reply: %v, want that the display can be unclaimed", err)
	}
	if err := unclaimError(refused, "k"); err != error(refused) {
		t.Errorf("refusal: %v, want no change", err)
	}
}

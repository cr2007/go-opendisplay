//go:build unix

package opendisplay

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStagedKeyOfAnotherUserIsRefused(t *testing.T) {
	own, planted := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)
	for name, plant := range map[string]func(path string) error{
		"open to others": func(path string) error { return os.Chmod(path, 0o666) },
		"a link": func(path string) error {
			if err := os.Rename(path, path+".target"); err != nil {
				return err
			}
			return os.Symlink(path+".target", path)
		},
		"a pipe": func(path string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return syscall.Mkfifo(path, 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "k")
			for p, k := range map[string][]byte{path: own, path + ".new": planted} {
				if err := SaveKey(p, k); err != nil {
					t.Fatal(err)
				}
			}
			if err := plant(path + ".new"); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				d, promoted, err := OpenKeyFile(sec2Fake(t, planted, secClaimed), path, "")
				opened := d != nil || promoted
				refused := !opened && isWrongKey(err) && strings.Contains(err.Error(), "not private")
				if !refused {
					t.Errorf("opened %v, error %v; want the wrong-key refusal and that the file is not private", opened, err)
				}
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the open waits for a file that is not private")
			}
			if got, _ := LoadKey(path, ""); !bytes.Equal(got, own) {
				t.Error("the key file changed")
			}
		})
	}
}

func TestStagedKeyIsAsPrivateAsTheKeyFile(t *testing.T) {
	const user, root, other = 1000, 0, 1001
	for name, c := range map[string]struct {
		owner     int
		mode      os.FileMode
		fileOwner int
		fileMode  os.FileMode
		runBy     int
		want      bool
	}{
		"normal":                           {user, 0o600, user, 0o600, user, true},
		"a drive with fixed modes":         {user, 0o777, user, 0o777, user, true},
		"sudo with the files of the user":  {user, 0o600, user, 0o600, root, true},
		"sudo made the staged file":        {root, 0o600, user, 0o600, root, true},
		"made by another user":             {other, 0o600, user, 0o600, user, false},
		"made by another user, sudo":       {other, 0o600, user, 0o600, root, false},
		"others can write the staged file": {user, 0o622, user, 0o600, user, false},
		"others can read the staged file":  {user, 0o644, user, 0o600, user, false},
		"an owner that is not known":       {-1, 0o600, -1, 0o600, user, false},
	} {
		if got := asPrivate(c.owner, c.mode, c.fileOwner, c.fileMode, c.runBy); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// TestFailedPromoteKeepsTheStagedKey checks that a staged key stays on the disk
// when the key file cannot take it. The key file is a pipe that gives the old key
// and is a folder before the save.
func TestFailedPromoteKeepsTheStagedKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k")
	staged := bytes.Repeat([]byte{2}, 16)
	if err := SaveKey(path+".new", staged); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	swapped := make(chan error, 1)
	go func() {
		w, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			swapped <- err
			return
		}
		err = errors.Join(os.Remove(path), os.Mkdir(path, 0o700))
		_, werr := w.WriteString(strings.Repeat("01", 16))
		swapped <- errors.Join(err, werr, w.Close())
	}()
	err := PromoteKey(path)
	if fi, serr := os.Stat(path); serr != nil || !fi.IsDir() {
		t.Fatalf("the promote did not read the old key: %v, %v", err, serr)
	}
	if err := <-swapped; err != nil {
		t.Fatal(err)
	}
	if err == nil {
		t.Error("no error, but the key file did not take the new key")
	}
	if got, err := LoadKey(path+".new", ""); !bytes.Equal(got, staged) {
		t.Errorf("the staged key is lost: %v", err)
	}
}

func TestRotationOnADriveWithFixedModes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k")
	own, staged := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)
	for p, k := range map[string][]byte{path: own, path + ".new": staged} {
		if err := SaveKey(p, k); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, promoted, err := OpenKeyFile(sec2Fake(t, staged, secClaimed), path, ""); err != nil || !promoted {
		t.Errorf("open after a rotation: promoted %v, %v; want the staged key in use", promoted, err)
	}
}

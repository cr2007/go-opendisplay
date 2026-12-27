//go:build unix

package opendisplay

import (
	"bytes"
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

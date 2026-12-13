//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestOwnSocketRefusesOtherOwner(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root owns the test file too")
	}
	mine := filepath.Join(t.TempDir(), "mine.sock")
	if err := os.WriteFile(mine, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !ownSocket(mine) {
		t.Error("own file refused")
	}
	if ownSocket("/") || ownSocket(filepath.Join(t.TempDir(), "none.sock")) {
		t.Error("a root-owned or missing path accepted")
	}
}

func TestPrivateDir(t *testing.T) {
	ok := filepath.Join(t.TempDir(), "ok")
	if err := os.Mkdir(ok, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := privateDir(ok); err != nil {
		t.Fatalf("private folder refused: %v", err)
	}
	open := filepath.Join(t.TempDir(), "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o770); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(ok, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{open, link, file, filepath.Join(ok, "none")} {
		if privateDir(d) == nil {
			t.Errorf("%s accepted", filepath.Base(d))
		}
	}
	if os.Getuid() != 0 && privateDir("/") == nil {
		t.Error("a folder of root accepted")
	}
}

func TestSocketPathWithoutRuntimeDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", tmp)
	p, err := socketPath(true)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(filepath.Dir(p)) != tmp || privateDir(filepath.Dir(p)) != nil {
		t.Fatalf("socket %s is not in a private folder of the temp folder", p)
	}
	if err := os.Chmod(filepath.Dir(p), 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := socketPath(true); err == nil {
		t.Fatal("folder open to all accepted")
	}
	t.Setenv("XDG_RUNTIME_DIR", filepath.Dir(p))
	if _, err := socketPath(true); err == nil {
		t.Fatal("runtime folder open to all accepted")
	}
}

func TestSocketPathRefusesLinkedFolder(t *testing.T) {
	tmp, other := t.TempDir(), t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", tmp)
	if err := os.Symlink(other, filepath.Join(tmp, fmt.Sprintf("opendisplay-%d", os.Getuid()))); err != nil {
		t.Fatal(err)
	}
	if p, err := socketPath(true); err == nil {
		t.Fatalf("linked folder accepted: %s", p)
	}
}

func TestDialMakesNoFolder(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", tmp)
	if c, err := dial(); err == nil {
		c.Close()
		t.Fatal("dial found a serve in an empty temp folder")
	}
	if ents, _ := os.ReadDir(tmp); len(ents) != 0 {
		t.Fatalf("dial made %d entries in the temp folder, want none", len(ents))
	}
}

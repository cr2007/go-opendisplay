package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAFailedPictureWriteKeepsTheOldFile(t *testing.T) {
	dir := t.TempDir()
	file, linked := filepath.Join(dir, "board.png"), filepath.Join(dir, "link.png")
	if err := os.WriteFile(file, []byte("old picture"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, linked); err != nil {
		t.Fatal(err)
	}
	render := func(limit, path string) (string, error) {
		cmd := exec.Command("sh", "-c", "ulimit -f "+limit+`; exec "$0" render-demo "$1"`, os.Args[0], path)
		cmd.Env = append(os.Environ(), "OD_CLI=1")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for _, path := range []string{file, linked} {
		out, err := render("1", path)
		if err == nil || !strings.Contains(out, "file too large") {
			t.Errorf("a write above the file size limit: %v, %s", err, out)
		}
		if b, _ := os.ReadFile(file); string(b) != "old picture" {
			t.Fatalf("the old picture is lost: the file holds %d bytes", len(b))
		}
	}
	if out, err := render("unlimited", linked); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	fi, err := os.Lstat(linked)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link is replaced")
	}
	if fi, err = os.Stat(file); err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o640 || fi.Size() < 1000 {
		t.Errorf("the new picture has mode %v and %d bytes, want 0640 and a whole picture", fi.Mode(), fi.Size())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".opendisplay-*")); len(left) > 0 {
		t.Errorf("a temporary file stays: %v", left)
	}
}

func TestWriteOutputWithoutARename(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores file modes")
	}
	dir := t.TempDir()
	file, fixed := filepath.Join(dir, "a.png"), filepath.Join(dir, "fixed.png")
	for path, mode := range map[string]os.FileMode{file: 0o600, fixed: 0o400} {
		if err := os.WriteFile(path, []byte("old"), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeOutput(fixed, []byte("new")); !os.IsPermission(err) {
		t.Errorf("a read-only file: %v, want permission denied", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if err := writeOutput(file, []byte("new")); err != nil {
		t.Errorf("a file in a folder that takes no new file: %v", err)
	}
	for path, want := range map[string]string{file: "new", fixed: "old"} {
		if b, _ := os.ReadFile(path); string(b) != want {
			t.Errorf("%s holds %q, want %q", filepath.Base(path), b, want)
		}
	}
}

func TestPictureThatIsAMount(t *testing.T) {
	if err := exec.Command("bwrap", "--bind", "/", "/", "true").Run(); err != nil {
		t.Skip("bwrap cannot make a mount here: ", err)
	}
	for _, folder := range []string{"--bind", "--ro-bind"} {
		dir, from := t.TempDir(), filepath.Join(t.TempDir(), "from.png")
		to := filepath.Join(dir, "a.png")
		for _, path := range []string{from, to} {
			if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("bwrap", "--bind", "/", "/", folder, dir, dir, "--bind", from, to, os.Args[0], "render-demo", to)
		cmd.Env = append(os.Environ(), "OD_CLI=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v: %s", folder, err, out)
		}
		if fi, err := os.Stat(from); err != nil || fi.Size() < 1000 {
			t.Errorf("%s: the mounted file has no new picture: %v", folder, err)
		}
	}
}

package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestOwnPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /dev or /proc paths on Windows")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "photo.png")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for path, own := range map[string]bool{"-": true, "/dev/null": true, "/proc/opendisplay-test": true, file: false, dir: false} {
		if got := ownPath(path); got != own {
			t.Errorf("ownPath(%q) = %v, want %v", path, got, own)
		}
	}
}

func TestWithLocalFilesKeepsPlainPaths(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "photo.png")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-preview", filepath.Join(dir, "out.png"), file}
	var got []string
	err := withLocalFiles(t.Context(), args, func(a []string) error { got = a; return nil })
	if err != nil || !slices.Equal(got, args) {
		t.Fatalf("run got %q, %v; want the same args %q", got, err, args)
	}
}

// emptyRuntimeDir gives the test its own runtime folder. The test fails when a
// file stays there.
func emptyRuntimeDir(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/null on Windows")
	}
	run := t.TempDir()
	if err := os.Chmod(run, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", run)
	t.Cleanup(func() {
		if left, err := os.ReadDir(run); err != nil || len(left) > 0 {
			t.Errorf("%v stays in the runtime folder, %v", left, err)
		}
	})
}

func TestWithLocalFilesEndsClean(t *testing.T) {
	emptyRuntimeDir(t)
	stop := errors.New("stop")
	for _, c := range []struct {
		image     string
		preview   bool
		err, want error
		runs      bool
	}{
		{"/dev/null", true, nil, nil, true},
		{"/dev/null", false, stop, stop, true},
		{"/proc/opendisplay-test", false, nil, os.ErrNotExist, false},
	} {
		ran := false
		err := withLocalFiles(t.Context(), []string{"-preview", "/dev/null", c.image}, func(args []string) error {
			ran = true
			if _, preview, _ := uploadPaths(args); c.preview {
				return os.WriteFile(preview, []byte("x"), 0o600)
			}
			return c.err
		})
		if !errors.Is(err, c.want) || ran != c.runs {
			t.Errorf("image %s, preview made %v: %v, run %v; want %v, run %v", c.image, c.preview, err, ran, c.want, c.runs)
		}
	}
}

func TestWithLocalFilesCopiesOwnPaths(t *testing.T) {
	emptyRuntimeDir(t)
	for _, args := range [][]string{{"/dev/null"}, {"--", "/dev/null"}} {
		var got []string
		err := withLocalFiles(t.Context(), args, func(a []string) error { got = a; return nil })
		copied := err == nil && len(got) == 2 && got[0] == "--" && got[1] != "/dev/null"
		if !copied {
			t.Errorf("args %q: run got %q, %v; want -- and a copy of the image", args, got, err)
		}
	}
	args := []string{"/dev/null", "/dev/null"}
	var got []string
	if err := withLocalFiles(t.Context(), args, func(a []string) error { got = a; return nil }); err != nil || !slices.Equal(got, args) {
		t.Errorf("two images: run got %q, %v; want the args as they are", got, err)
	}
}

func TestWriteLimitedCopiesOneByteOverTheLimit(t *testing.T) {
	if runtime.GOOS == "windows" || testing.Short() {
		t.Skip("needs /dev/zero and a copy of 256 MiB")
	}
	to := filepath.Join(t.TempDir(), "image")
	if err := writeLimited(to, "/dev/zero"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(to)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != maxImageBytes+1 {
		t.Fatalf("copy of /dev/zero has %d bytes, want %d", fi.Size(), maxImageBytes+1)
	}
}

func TestErrorOfALocalFileNamesThePathOfTheCaller(t *testing.T) {
	run := t.TempDir()
	if err := os.Chmod(run, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", run)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; _ = r.Close() })
	_ = w.Close()
	err = withLocalFiles(t.Context(), []string{"-"}, func(a []string) error {
		return usagef("decode %s: unknown format", a[len(a)-1])
	})
	var usage *usageError
	named := err != nil && err.Error() == "decode stdin: unknown format"
	if !named || !errors.As(err, &usage) {
		t.Errorf("error %v, want the name stdin and a usage error", err)
	}
}

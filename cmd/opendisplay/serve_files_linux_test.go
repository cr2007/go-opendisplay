package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

// serveOnSim starts a serve with an open stdin pipe on a fake BlueZ, waits
// until it serves, and gives the CLI.
func serveOnSim(t *testing.T) func(args ...string) *exec.Cmd {
	t.Helper()
	cli := cliOn(t, bluezsim.Start(t, mono.config()))
	srv := cli("serve", "-d", bluezsim.Address)
	if _, err := srv.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := srv.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Process.Kill(); _ = srv.Wait() })
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		if strings.Contains(sc.Text(), "Serving") {
			go func() { _, _ = io.Copy(io.Discard, out) }()
			return cli
		}
	}
	t.Fatal("serve did not start")
	return nil
}

func TestServeReadsTheFilesOfTheCaller(t *testing.T) {
	t.Parallel()
	cli := serveOnSim(t)
	img, err := os.ReadFile(stripes(t, mono, "a.png"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"-", "/dev/stdin", "/proc/self/fd/0", "/dev/fd/3"} {
		cmd := cli("upload", "-d", bluezsim.Address, path)
		cmd.Stdin = bytes.NewReader(img)
		if path == "/dev/fd/3" {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			go func() { _, _ = w.Write(img); _ = w.Close() }()
			cmd.Stdin, cmd.ExtraFiles = nil, []*os.File{r}
			t.Cleanup(func() { _ = r.Close() })
		}
		if code, out := output(t, cmd); code != 0 || !strings.Contains(out, "Done in") {
			t.Fatalf("upload %s: exit %d\n%s", path, code, out)
		}
	}
	cmd := cli("upload", "-d", bluezsim.Address, "-dry-run", "-preview", "/dev/stdout", "-")
	cmd.Stdin = bytes.NewReader(img)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(&stdout); err != nil {
		t.Fatalf("-preview /dev/stdout: %v", err)
	}
}

func TestServeRefusesAFifoFromAnOlderCaller(t *testing.T) {
	sv := fakeServe(t)
	fifo, img := filepath.Join(t.TempDir(), "fifo"), stripes(t, mono, "a.png")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--", fifo}, {"--", "/dev/stdin"}, {"--", "-"},
		{"-dry-run", "-state", fifo, img}, {"-dry-run", "-state=/dev/stdin", "--", img},
		{"-dry-run", "-preview", fifo, img}, {"-dry-run", "-preview=/dev/stdout", "--", img},
	} {
		done := make(chan error, 1)
		go func() {
			_, err := sv.s.execArgs(append([]string{"upload"}, args...), nil)
			done <- err
		}()
		select {
		case err := <-done:
			if _, ok := err.(*usageError); !ok {
				t.Errorf("upload %v: %v, want a usage error", args, err)
			}
		case <-time.After(slow * 5 * time.Second):
			t.Fatalf("upload %v blocks", args)
		}
	}
}

func TestServeErrorNamesTheFileOfTheCaller(t *testing.T) {
	t.Parallel()
	cli := serveOnSim(t)
	for path, want := range map[string]string{"-": "decode stdin:", "/dev/stdin": "decode /dev/stdin:"} {
		cmd := cli("upload", "-d", bluezsim.Address, path)
		cmd.Stdin = strings.NewReader("no image")
		if code, out := output(t, cmd); code != 1 || !strings.Contains(out, want) {
			t.Errorf("upload %s: exit %d, want 1 and %q\n%s", path, code, want, out)
		}
	}
}

func TestServeKeepsTheKeyOfAPipe(t *testing.T) {
	t.Parallel()
	key := []byte("0123456789abcdef")
	s := bluezsim.Start(t, mono.config())
	if err := s.Display.SetKey(key); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_, _ = io.WriteString(w, hex.EncodeToString(key)+"\n")
	_ = w.Close()
	cli := cliOn(t, s)
	srv := cli("serve", "-d", bluezsim.Address, "-key-file", "/dev/fd/3")
	srv.ExtraFiles = []*os.File{r}
	log := &lockedBuffer{}
	srv.Stderr = log
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Process.Kill(); _ = srv.Wait() })
	waitFor(t, log, "Serving")
	for _, when := range []string{"before", "after"} {
		if code, out := output(t, cli("buzz", "-d", bluezsim.Address)); code != 0 {
			t.Fatalf("buzz %s the link drop: exit %d\n%s", when, code, out)
		}
		s.Remove()
		time.Sleep(slow * 300 * time.Millisecond)
	}
}

func TestExifFromAPipe(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	cli := cliOn(t, s)
	file := jpegWithOrientation(t, 6, binary.BigEndian)
	img, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	for _, path := range []string{file, "-", "/dev/stdin"} {
		preview := filepath.Join(t.TempDir(), "p.png")
		cmd := cli("upload", "-d", bluezsim.Address, "-dry-run", "-exif", "-preview", preview, path)
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		end := begin(t, cmd)
		_, _ = in.Write(img)
		_ = in.Close()
		if code, out := end(); code != 0 {
			t.Errorf("upload -exif %s: exit %d\n%s", path, code, out)
			continue
		}
		got, err := os.ReadFile(preview)
		if err != nil {
			t.Fatal(err)
		}
		if want == nil {
			want = got
		}
		if !bytes.Equal(got, want) {
			t.Errorf("upload -exif %s: the image is not the one of the file", path)
		}
	}
}

func TestServeGivesAPreviewTheUmaskOfTheCaller(t *testing.T) {
	t.Parallel()
	cli := serveOnSim(t)
	img, dir := stripes(t, mono, "a.png"), t.TempDir()
	for _, c := range []struct {
		umask string
		want  os.FileMode
	}{{"077", 0o600}, {"022", 0o644}, {"027", 0o640}} {
		file := filepath.Join(dir, c.umask+".png")
		up := cli("upload", "-d", bluezsim.Address, "-dry-run", "-preview", file, img)
		cmd := exec.Command("sh", append([]string{"-c", "umask " + c.umask + `; exec "$@"`, "sh"}, up.Args...)...)
		cmd.Env = up.Env
		if code, out := output(t, cmd); code != 0 {
			t.Fatalf("exit %d\n%s", code, out)
		}
		fi, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != c.want {
			t.Errorf("umask %s: mode %o, want %o", c.umask, got, c.want)
		}
	}
}

func TestServeAnswersAfterAStatePipe(t *testing.T) {
	t.Parallel()
	cli := serveOnSim(t)
	fifo := filepath.Join(t.TempDir(), "state")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out := output(t, cli("upload", "-d", bluezsim.Address, "-state", fifo, stripes(t, mono, "a.png")))
	if code != 2 || !strings.Contains(out, "error: -state") {
		t.Errorf("upload -state PIPE: exit %d, want 2 and an error that names -state\n%s", code, out)
	}
	if code, out := output(t, cli("info", "-d", bluezsim.Address)); code != 0 {
		t.Errorf("the next call: exit %d, want 0\n%s", code, out)
	}
}

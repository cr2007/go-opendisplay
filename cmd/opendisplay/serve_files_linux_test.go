package main

import (
	"bufio"
	"bytes"
	"image/png"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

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

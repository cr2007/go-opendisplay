package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

// pathOf makes a path of kind in dir that holds data, or that takes it for an
// output, and gives it to cmd. Call end after cmd ended.
func pathOf(t *testing.T, cmd *exec.Cmd, kind, dir string, data []byte, output bool) (path string, end func()) {
	t.Helper()
	path, end = filepath.Join(dir, kind), func() {}
	var err error
	switch kind {
	case "file":
		err = os.WriteFile(path, data, 0o600)
	case "folder":
		err = os.Mkdir(path, 0o700)
	case "missing":
		path = filepath.Join(dir, "none", "file")
	case "-":
		path, cmd.Stdin = "-", bytes.NewReader(data)
	case "/dev/fd/3":
		r, w, perr := os.Pipe()
		if perr != nil {
			t.Fatal(perr)
		}
		_, err = w.Write(data)
		_ = w.Close()
		path, cmd.ExtraFiles, end = kind, []*os.File{r}, func() { _ = r.Close() }
	case "fifo":
		err = syscall.Mkfifo(path, 0o600)
		done := make(chan struct{})
		go func() {
			defer close(done)
			if output {
				_, _ = os.ReadFile(path)
				return
			}
			_ = os.WriteFile(path, data, 0)
		}()
		end = func() {
			for {
				select {
				case <-done:
					return
				case <-time.After(10 * time.Millisecond):
				}
				if both, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
					_ = both.Close()
				}
			}
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return path, end
}

func TestServeAndADirectCallAgreeOnEachPath(t *testing.T) {
	t.Parallel()
	img := stripes(t, mono, "a.png")
	data, err := os.ReadFile(img)
	if err != nil {
		t.Fatal(err)
	}
	changes := regexp.MustCompile(`[0-9]+(\.[0-9]+)? m?s|-[0-9]{4,}`)
	for _, c := range []struct {
		args   []string
		output bool
		kinds  string
	}{
		{[]string{"upload", "PATH"}, false, "file folder missing - /dev/fd/3 fifo"},
		{[]string{"upload", "-exif", "PATH"}, false, "file folder missing - /dev/fd/3 fifo"},
		{[]string{"upload", "-dry-run", "-preview", "PATH", img}, true, "file folder missing - /dev/fd/3 fifo"},
		{[]string{"upload", "-dry-run", "-state", "PATH", img}, false, "file folder missing - /dev/fd/3 fifo"},
		{[]string{"export-config", "PATH"}, true, "file folder missing - /dev/fd/3"},
		{[]string{"backup-config", "PATH"}, true, "file folder missing - /dev/fd/3"},
		{[]string{"info", "-key-file", "PATH"}, false, "file folder missing - /dev/fd/3 fifo"},
	} {
		t.Run(strings.TrimSuffix(strings.Join(c.args, " "), " "+img), func(t *testing.T) {
			t.Parallel()
			direct, served := cliOn(t, bluezsim.Start(t, mono.config())), serveOnSim(t)
			for kind := range strings.FieldsSeq(c.kinds) {
				run := func(cli func(...string) *exec.Cmd) (int, string) {
					cmd, dir := cli(c.args[0], "-d", bluezsim.Address), t.TempDir()
					path, end := pathOf(t, cmd, kind, dir, data, c.output)
					defer end()
					for _, a := range c.args[1:] {
						cmd.Args = append(cmd.Args, strings.Replace(a, "PATH", path, 1))
					}
					cmd.Dir = dir
					code, out := output(t, cmd)
					return code, changes.ReplaceAllString(strings.ReplaceAll(out, dir, "DIR"), "N")
				}
				dcode, dout := run(direct)
				scode, sout := run(served)
				if c.args[0] == "info" {
					noNote := dcode != 1 || scode != 0 || !strings.Contains(sout, "did not use -key-file")
					if noNote {
						t.Errorf("%v, %s: direct exit %d, serve exit %d; want 1, and 0 with the note\n%s", c.args, kind, dcode, scode, sout)
					}
					continue
				}
				if dcode != scode || dout != sout {
					t.Errorf("%v, %s:\ndirect: exit %d %s\nserve:  exit %d %s", c.args, kind, dcode, dout, scode, sout)
				}
			}
		})
	}
}

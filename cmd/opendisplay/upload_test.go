package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

func uploadShell(t *testing.T, p panel) (*shell, *fakeDisplay, *bytes.Buffer) {
	t.Helper()
	fd, err := fakeDisplayWith(p.config())
	if err != nil {
		t.Fatal(err)
	}
	dev, err := opendisplay.Open(fd, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := &link{dev: dev, f: ble.Found{Name: "OD000000", Address: "AA:BB:CC:DD:EE:FF"}}
	var o, e bytes.Buffer
	stdout, stderr, st.tty = &o, &e, false
	t.Cleanup(func() { stdout, stderr = os.Stdout, os.Stderr })
	return &shell{base: context.Background(), open: func(context.Context) (*link, error) { return l, nil }}, fd, &e
}

func TestUploadOnFake(t *testing.T) {
	p := panel{0, 400, 300}
	dir := t.TempDir()
	img, prev, state := stripes(t, p, "a.png"), filepath.Join(dir, "p.png"), filepath.Join(dir, "s.bin")
	for _, c := range []struct {
		line, want string
		sent       bool
	}{
		{"upload " + img, "Done in", true},
		{"upload -refresh fast -no-compress -rotate 180 " + img, "Done in", true},
		{"upload -exact " + img, "Done in", true},
		{"upload -dry-run -preview " + prev + " " + img, "Dry run: frame 15.0 kB", false},
		{"upload -state " + state + " " + img, "Done in", true},
		{"upload -state " + state + " " + img, "Done in", true},
	} {
		s, fd, errOut := uploadShell(t, p)
		if _, err := s.exec(c.line, nil); err != nil {
			t.Fatalf("%s: %v\n%s", c.line, err, errOut)
		}
		if !strings.Contains(errOut.String(), c.want) {
			t.Errorf("%s: stderr %q, want %q", c.line, errOut, c.want)
		}
		if sent := len(fd.image) > 0; sent != c.sent {
			t.Errorf("%s: frame sent %v, want %v", c.line, sent, c.sent)
		}
	}
	if _, err := os.Stat(prev); err != nil {
		t.Errorf("no preview file: %v", err)
	}
}

func TestUploadFlagErrors(t *testing.T) {
	p := panel{0, 400, 300}
	img := stripes(t, p, "a.png")
	for line, want := range map[string]string{
		"upload -rotate 45 " + img:        "-rotate must be a multiple of 90",
		"upload -dither bogus " + img:     "bogus",
		"upload -refresh slow " + img:     "-refresh must be full or fast",
		"upload -exact -rotate 90 " + img: "",
		"upload missing.png":              "missing.png",
	} {
		s, fd, _ := uploadShell(t, p)
		_, err := s.exec(line, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %q", line, err, want)
		}
		if len(fd.image) > 0 {
			t.Errorf("%s: a frame was sent", line)
		}
	}
}

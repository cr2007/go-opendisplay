package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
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
		"upload -full-after 3 " + img:     "-full-after works only with -state",
		"upload -verify " + img:           "-verify works only with -state",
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

// TestUploadSendsPreparedFrame checks that the CLI sends the frame of
// opendisplay.Prepare, for a gradient that the dither must spread.
func TestUploadSendsPreparedFrame(t *testing.T) {
	for _, p := range []panel{{0, 400, 300}, {4, 400, 300}, {6, 400, 300}} {
		w, h := 3*p.w/2, p.h
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.Set(x, y, color.RGBA{uint8(x * 255 / (w - 1)), uint8(y * 255 / (h - 1)), uint8((x + y) * 255 / (w + h - 2)), 255})
			}
		}
		path := filepath.Join(t.TempDir(), "gradient.png")
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		s, fd, errOut := uploadShell(t, p)
		if _, err := s.exec("upload -no-compress "+path, nil); err != nil {
			t.Fatalf("%v: %v\n%s", p, err, errOut)
		}
		want, _, err := opendisplay.Prepare(img, p.target(t), opendisplay.PrepareOptions{Fit: imaging.FitContain, Dither: dither.DefaultOptions()})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(fd.image, want) {
			t.Errorf("%v: the display got %d bytes that differ from the %d bytes of Prepare", p, len(fd.image), len(want))
		}
	}
}

func TestADashIsNoOutputFile(t *testing.T) {
	t.Chdir(t.TempDir())
	img := stripes(t, panel{0, 400, 300}, "a.png")
	for _, line := range []string{"export-config -", "backup-config -", "upload -preview - " + img, "upload -state - " + img} {
		s, _, _ := uploadShell(t, panel{0, 400, 300})
		_, err := s.exec(line, nil)
		if _, ok := errors.AsType[*usageError](err); !ok {
			t.Errorf("%s: %v, want a usage error", line, err)
		}
		if _, err := os.Lstat("-"); err == nil {
			t.Fatalf("%s made a file with the name -", line)
		}
	}
}

func TestReadLimitedReadsAllOfItsInput(t *testing.T) {
	if testing.Short() {
		t.Skip("reads 256 MiB")
	}
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	if data, err := readLimited(iotest.OneByteReader(bytes.NewReader(b.Bytes())), "in"); err != nil || !bytes.Equal(data, b.Bytes()) {
		t.Fatalf("an image that comes byte by byte: %v", err)
	}
	big := io.MultiReader(bytes.NewReader(b.Bytes()), bytes.NewReader(make([]byte, maxImageBytes)))
	if _, err := readLimited(big, "in"); err == nil || !strings.Contains(err.Error(), "MiB limit") {
		t.Fatalf("an image above the limit: %v", err)
	}
}

func TestDecodeImageTakesASideAtMaxSide(t *testing.T) {
	for _, r := range []image.Rectangle{image.Rect(0, 0, imaging.MaxSide, 1), image.Rect(0, 0, 1, imaging.MaxSide)} {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(r)); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), "side.png")
		if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := decodeImage(t.Context(), file); err != nil {
			t.Errorf("a %dx%d image: %v", r.Dx(), r.Dy(), err)
		}
	}
}

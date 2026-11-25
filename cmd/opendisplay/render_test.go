package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
)

func TestRenderDemo(t *testing.T) {
	file := filepath.Join(t.TempDir(), "demo.png")
	if code, _, errOut := runCLI(t, "render-demo", "-dark", file); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := img.(*image.Paletted)
	if !ok || len(p.Palette) != 2 || p.Bounds() != image.Rect(0, 0, 800, 480) {
		t.Fatalf("got %T %v, want an 800x480 two-colour PNG", img, img.Bounds())
	}
	// The PNG passes the -exact check for an 800x480 panel.
	if err := checkExact(img, opendisplay.Target{Width: 800, Height: 480}, 0); err != nil {
		t.Fatal(err)
	}
}

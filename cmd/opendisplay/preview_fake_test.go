package main

// A fake display for the preview tests: tuitest runs the real program on
// it, and steep runs the model on it.

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/palettes"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

// panel is a fake display.
type panel struct{ scheme, w, h int }

func (p panel) String() string { return fmt.Sprintf("%d %dx%d", p.scheme, p.w, p.h) }

func (p panel) config() *config.Config {
	c := fakeConfig()
	c.Displays = []config.DisplayConfig{{PixelWidth: uint16(p.w), PixelHeight: uint16(p.h), ColorScheme: uint8(p.scheme)}}
	return c
}

func (p panel) target(t *testing.T) opendisplay.Target {
	t.Helper()
	caps, err := p.config().Capabilities()
	if err != nil {
		t.Fatal(err)
	}
	return opendisplay.TargetFor(caps)
}

// fakePreviewShell is a shell on a fake display with panel p. The display
// writes each frame it gets to the file out, when out is set.
func fakePreviewShell(ctx context.Context, p panel, out string) (*shell, error) {
	fd, err := fakeDisplayWith(p.config())
	if err != nil {
		return nil, err
	}
	fd.out = out
	dev, err := opendisplay.Open(fd, nil)
	if err != nil {
		return nil, err
	}
	l := &link{dev: dev, f: ble.Found{Name: "OD000000", Address: "AA:BB:CC:DD:EE:FF"}}
	if _, err := l.config(); err != nil {
		return nil, err
	}
	s := &shell{base: ctx, l: l}
	s.open = func(context.Context) (*link, error) {
		s.stop = func() bool { return true }
		return l, nil
	}
	return s, nil
}

// stripes is an image with one stripe in each ink of p. The dither has no
// error to spread there, so the screen holds flat runs and the goldens stay small.
func stripes(t *testing.T, p panel, name string) string {
	t.Helper()
	tg := p.target(t)
	pal, err := palettes.ForDisplay(tg.PanelIC, p.scheme, true)
	if err != nil {
		t.Fatal(err)
	}
	inks := pal.Preview()
	img := image.NewRGBA(image.Rect(0, 0, p.w, p.h))
	for x := range p.w {
		c := color.RGBAModel.Convert(inks[x*len(inks)/p.w])
		for y := range p.h {
			img.Set(x, y, c)
		}
	}
	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

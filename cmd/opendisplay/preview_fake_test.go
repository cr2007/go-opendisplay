package main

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

type panel struct{ scheme, w, h int }

var mono, small = panel{0, 800, 480}, panel{0, 296, 128}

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

var (
	previewClosed func()
	previewHold   uint16
	previewDrop   uint16
)

// fakePreviewShell gives a shell on a fake display of panel p that writes the
// last image to the file out. Each close of the link calls previewClosed. A
// write of previewHold waits for the close, and previewDrop drops the link.
func fakePreviewShell(ctx context.Context, p panel, out string) (*shell, error) {
	fd, err := fakeDisplayWith(p.config())
	if err != nil {
		return nil, err
	}
	fd.out, fd.onClose, fd.hold, fd.drop = out, previewClosed, previewHold, previewDrop
	return shellOn(ctx, fd)
}

// shellOn gives a shell on the display behind tr, with its config read. The
// end of the context of an open closes tr, as it does in reopen.
func shellOn(ctx context.Context, tr opendisplay.Transport) (*shell, error) {
	dev, err := opendisplay.Open(tr, nil)
	if err != nil {
		return nil, err
	}
	l := &link{dev: dev, conn: &ble.Conn{}, f: ble.Found{Name: "OD000000", Address: "AA:BB:CC:DD:EE:FF"}}
	if _, err := l.config(); err != nil {
		return nil, err
	}
	s := &shell{base: ctx, l: l}
	s.open = func(ctx context.Context) (*link, error) {
		s.stop = context.AfterFunc(ctx, func() { _ = tr.Close() })
		return l, nil
	}
	return s, nil
}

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

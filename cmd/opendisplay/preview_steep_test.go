package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"getsteep.dev/steep"
	"getsteep.dev/steep/snapshot"
)

func steepPreview(t *testing.T, p panel, opts ...steep.Option) *steep.Harness {
	t.Helper()
	src, _, err := decodeImage(t.Context(), "../../testdata/bench/photo.png")
	if err != nil {
		t.Fatal(err)
	}
	sh, err := fakePreviewShell(t.Context(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	m := newPreview(t.Context(), "photo.png", src, false, false)
	m.connect = func() tea.Msg {
		now := linkValues(sh.l)
		now.sh = sh
		return now
	}
	h := steep.NewHarness(t, m, append([]steep.Option{steep.WithWindowSize(120, 36), steep.WithTimeout(slow * 10 * time.Second)}, opts...)...)
	m.post = func(msg tea.Msg) { h.SendProgram(msg) }
	if dir := os.Getenv("STEEP_STILLS"); dir != "" {
		t.Cleanup(func() {
			f, err := os.Create(filepath.Join(dir, filepath.Base(t.Name())+".png"))
			if err == nil {
				defer f.Close()
				err = png.Encode(f, h.Image())
			}
			if err != nil {
				t.Log(err)
			}
		})
	}
	return h.Wait("OD000000").WaitNot("waiting for the display").WaitSettle()
}

var keepGlyphs = snapshot.WithSpinners(true)

func TestSteepPreviewColourLevels(t *testing.T) {
	t.Parallel()
	for _, c := range []steep.ColorProfile{steep.ColorTrueColor, steep.ColorANSI256, steep.ColorANSI, steep.ColorASCII} {
		t.Run(c.String(), func(t *testing.T) {
			t.Parallel()
			steepPreview(t, panel{3, 800, 480}, steep.WithColor(c)).AssertSnapshot(keepGlyphs)
		})
	}
}

func TestSteepPreviewZoomAndSend(t *testing.T) {
	t.Parallel()
	steepPreview(t, panel{3, 800, 480}, steep.WithColor(steep.ColorTrueColor)).
		Key("z").Wait("1:1 at 358,209").
		Key("L").Wait("1:1 at 378,209").
		AssertSnapshot(keepGlyphs).
		Key("s").Wait("Full refresh in", steep.WithTimeout(slow*time.Minute))
}

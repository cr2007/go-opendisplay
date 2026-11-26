package main

// steep runs the preview model in a real tea.Program on the Ghostty VT
// emulator: a second terminal next to the tuitest one.

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"getsteep.dev/steep"
	"getsteep.dev/steep/snapshot"
)

// steepPreview runs the preview of the bench photo on fake panel p.
// With STEEP_STILLS set to a folder, each test saves a PNG of its last screen there.
func steepPreview(t *testing.T, p panel, opts ...steep.Option) *steep.Harness {
	t.Helper()
	src, err := decodeImage("../../testdata/bench/photo.png")
	if err != nil {
		t.Fatal(err)
	}
	old := previewShell
	previewShell = func(ctx context.Context, _ *devFlags) (*shell, error) { return fakePreviewShell(ctx, p, "") }
	t.Cleanup(func() { previewShell = old })
	m := newPreview(t.Context(), "photo.png", src, false, false)
	m.connect = func() tea.Msg { return connectPreview(t.Context(), &devFlags{}) }
	h := steep.NewHarness(t, m, append([]steep.Option{steep.WithWindowSize(120, 36), steep.WithTimeout(10 * time.Second)}, opts...)...)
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

// keepGlyphs keeps the block and shade glyphs in a snapshot. steep takes
// them for spinner frames and writes "?" by default, but the screen of a
// test is still when it is saved.
var keepGlyphs = snapshot.WithSpinners(true)

// The same screen at each colour level of the terminal: half blocks in
// colour, shade glyphs with no colour.
func TestSteepPreviewColourLevels(t *testing.T) {
	for _, c := range []steep.ColorProfile{steep.ColorTrueColor, steep.ColorANSI256, steep.ColorANSI, steep.ColorASCII} {
		t.Run(c.String(), func(t *testing.T) {
			steepPreview(t, panel{3, 800, 480}, steep.WithColor(c)).AssertSnapshot(keepGlyphs)
		})
	}
}

// Zoom, pan and send on the second terminal.
func TestSteepPreviewZoomAndSend(t *testing.T) {
	steepPreview(t, panel{3, 800, 480}, steep.WithColor(steep.ColorTrueColor)).
		Key("z").Wait("1:1 at 358,209").
		Key("L").Wait("1:1 at 378,209").
		AssertSnapshot(keepGlyphs).
		Key("s").Wait("Full refresh in", steep.WithTimeout(time.Minute)) // the time in the text varies, so no snapshot here
}

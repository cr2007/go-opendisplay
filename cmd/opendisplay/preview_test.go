package main

import (
	"context"
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	opendisplay "github.com/cr2007/go-opendisplay"
)

// testPreview is a preview with a gradient source, text blocks, no motion,
// and a mono 800x480 display that answered.
func testPreview(t *testing.T) *previewModel {
	t.Helper()
	src := image.NewRGBA(image.Rect(0, 0, 400, 240))
	for y := range 240 {
		for x := range 400 {
			v := uint8(x * 255 / 399)
			src.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	m := newPreview(context.Background(), "photo.png", src, false, false)
	// Ticks fire at once; the long status timer never fires.
	m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		if d > time.Second {
			return nil
		}
		return func() tea.Msg { return msg }
	}
	drive(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	drive(m, linkMsg{name: "OD000000", volume: 30,
		t: opendisplay.Target{Width: 800, Height: 480, ColorScheme: 0, PanelIC: -1}})
	return m
}

// drive feeds msg to m and runs the commands it returns, as the program does.
func drive(m *previewModel, msg tea.Msg) {
	queue := []tea.Msg{msg}
	for n := 0; len(queue) > 0 && n < 200; n++ {
		msg, queue = queue[0], queue[1:]
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				if c != nil {
					queue = append(queue, c())
				}
			}
			continue
		}
		if _, cmd := m.Update(msg); cmd != nil {
			queue = append(queue, cmd())
		}
	}
}

func press(s string) tea.KeyPressMsg {
	switch s {
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	}
	return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
}

func plain(m *previewModel) string { return ansi.Strip(m.View().Content) }

func TestPreviewDithersWhenLinked(t *testing.T) {
	m := testPreview(t)
	if m.cur == nil || m.cur.idx.Rect.Dx() != 800 {
		t.Fatal("no dithered frame after the link came up")
	}
	v := plain(m)
	for _, want := range []string{"photo.png", "OD000000", "800 × 480", "burkes", "volume", "30%", "s send"} {
		if !strings.Contains(v, want) {
			t.Errorf("view has no %q:\n%s", want, v)
		}
	}
	if strings.ContainsRune(m.View().Content, '\u2014') {
		t.Error("the view has an em dash")
	}
}

// Arrows move the focus and change the value; a change dithers again.
func TestPreviewControls(t *testing.T) {
	m := testPreview(t)
	first := m.cur
	drive(m, press("right")) // dither is first: the next mode
	if got := m.ctrls[0].value(); got != m.ctrls[0].opts[1] {
		t.Fatalf("dither %q, want %q", got, m.ctrls[0].opts[1])
	}
	if m.cur == first || m.cur.opts.Dither.Mode.String() != m.ctrls[0].opts[1] {
		t.Fatal("the change did not dither again")
	}
	drive(m, press("up")) // wraps to the last control
	if m.focus != len(m.ctrls)-1 {
		t.Fatalf("focus %d after up from the top", m.focus)
	}
	drive(m, press("down"))
	drive(m, press("down")) // fit
	drive(m, press("down")) // rotate
	drive(m, press("down")) // exposure
	exp := m.ctrls[m.focus]
	if exp.name != "exposure" {
		t.Fatalf("focus on %s, want exposure", exp.name)
	}
	for range 100 {
		drive(m, press("right"))
	}
	if exp.v != exp.hi || m.cur.opts.Dither.Exposure != exp.hi {
		t.Fatalf("exposure %.2f, frame %.2f; want the maximum %.2f", exp.v, m.cur.opts.Dither.Exposure, exp.hi)
	}
}

// A late result of old settings does not replace the current frame.
func TestPreviewDropsStaleFrames(t *testing.T) {
	m := testPreview(t)
	cur := m.cur
	drive(m, ditherMsg{gen: m.gen - 1, f: &frame{}})
	if m.cur != cur {
		t.Fatal("a stale frame replaced the current one")
	}
}

func TestPreviewCompare(t *testing.T) {
	m := testPreview(t)
	drive(m, press("c"))
	if !m.compare || len(m.cmp) != 4 {
		t.Fatalf("compare %v with %d frames", m.compare, len(m.cmp))
	}
	v := plain(m)
	for i, f := range m.cmp {
		if !strings.Contains(v, string(rune('1'+i))+" "+f.label) {
			t.Errorf("no label %d %s:\n%s", i+1, f.label, v)
		}
	}
	pick := m.cmp[2].label
	drive(m, press("3"))
	if m.compare || m.ctrls[0].value() != pick || m.cur.opts.Dither.Mode.String() != pick {
		t.Fatalf("after 3: compare %v, dither %s, want %s", m.compare, m.ctrls[0].value(), pick)
	}
}

// The volume waits for enter: it restarts the display.
func TestPreviewVolumeWaits(t *testing.T) {
	m := testPreview(t)
	m.focus = len(m.ctrls) - 1
	vol := m.ctrls[m.focus]
	if vol.name != "volume" {
		t.Fatalf("last control %s", vol.name)
	}
	drive(m, press("right"))
	if vol.v != 31 || !vol.pending || !strings.Contains(plain(m), "enter") {
		t.Fatalf("volume %.0f pending %v:\n%s", vol.v, vol.pending, plain(m))
	}
}

func TestPreviewSmallWindow(t *testing.T) {
	m := testPreview(t)
	drive(m, tea.WindowSizeMsg{Width: 40, Height: 10})
	if !strings.Contains(plain(m), "larger") {
		t.Fatalf("%s", plain(m))
	}
}

// Compare mode before its four frames arrive still draws the single frame,
// which can fill the whole area: it has no label row.
func TestPreviewCompareBeforeFrames(t *testing.T) {
	m := testPreview(t)
	drive(m, tea.WindowSizeMsg{Width: 200, Height: 30}) // the frame fills the height
	m.compare, m.cmp = true, nil
	if v := plain(m); !strings.Contains(v, "compare") {
		t.Fatalf("%s", v)
	}
}

// With -no-motion, a slow dither still shows a busy text that does not move.
func TestPreviewStillBusyText(t *testing.T) {
	m := testPreview(t)
	var waits []time.Duration
	m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		waits = append(waits, d)
		return nil
	}
	drive(m, press("right")) // a new dither mode starts a dither
	if !slices.ContainsFunc(waits, func(d time.Duration) bool { return d > 150*time.Millisecond && d < time.Second }) {
		t.Fatalf("no redraw is due after the busy delay: %v", waits)
	}
}

// z shows the panel pixels 1:1, one pixel in each half cell, from the
// middle of the frame; shift with an arrow (or H J K L) pans and stops at
// the edges; z again fits the whole frame.
func TestPreviewZoom(t *testing.T) {
	m := testPreview(t) // 120 x 36 window: an 83 x 31 cell image area
	drive(m, press("z"))
	p := m.placements()
	if len(p) != 1 || p[0].cols != 83 || p[0].rows != 31 || p[0].crop != image.Rect(358, 209, 441, 271) {
		t.Fatalf("zoom placements %+v", p)
	}
	drive(m, press("L"))
	if got := m.placements()[0].crop.Min.X; got != 378 {
		t.Fatalf("after a pan right the crop starts at x %d, want 378", got)
	}
	for range 50 {
		drive(m, press("L"))
		drive(m, tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift})
	}
	if c := m.placements()[0].crop; c.Max != image.Pt(800, 480) {
		t.Fatalf("pan past the edge: crop %v", c)
	}
	if v := plain(m); !strings.Contains(v, "1:1") || !strings.Contains(v, "pan") {
		t.Fatalf("zoom is not shown:\n%s", v)
	}
	drive(m, press("z"))
	if c := m.placements()[0].crop; c != m.cur.view.Bounds() {
		t.Fatalf("fit after zoom: crop %v", c)
	}
}

// The compare grid fits its four frames, so with the zoom on it shows no
// zoom mark and no pan hint, and a pan key does nothing.
func TestPreviewCompareHidesZoom(t *testing.T) {
	m := testPreview(t)
	drive(m, press("z"))
	pan := m.pan
	drive(m, press("c"))
	drive(m, press("L"))
	if v := plain(m); strings.Contains(v, "1:1 at") || strings.Contains(v, " pan") || m.pan != pan {
		t.Fatalf("zoom shows in the compare grid (pan %v, was %v):\n%s", m.pan, pan, v)
	}
}

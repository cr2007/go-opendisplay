package main

import (
	"context"
	"errors"
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	opendisplay "github.com/cr2007/go-opendisplay"
)

// testPreview gives a preview model of a grey ramp on a 120x36 terminal, with
// the data of an 800x480 panel. It has no link to a display.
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
	m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		if d >= time.Second {
			return nil
		}
		return func() tea.Msg { return msg }
	}
	drive(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	drive(m, linkMsg{name: "OD000000", volume: 30,
		t: opendisplay.Target{Width: 800, Height: 480, ColorScheme: 0, PanelIC: -1}})
	return m
}

// onShell gives testPreview with the link and the values of sh.
func onShell(t *testing.T, sh *shell) *previewModel {
	t.Helper()
	m, now := testPreview(t), linkValues(sh.l)
	if now.err != nil {
		t.Fatal(now.err)
	}
	now.sh = sh
	drive(m, now)
	m.post = func(tea.Msg) {}
	return m
}

// drive gives msg to m and runs the commands it makes, 200 messages at most.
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

func TestPreviewControls(t *testing.T) {
	m := testPreview(t)
	first := m.cur
	drive(m, press("right"))
	if got := m.ctrls[0].value(); got != m.ctrls[0].opts[1] {
		t.Fatalf("dither %q, want %q", got, m.ctrls[0].opts[1])
	}
	if m.cur == first || m.cur.opts.Dither.Mode.String() != m.ctrls[0].opts[1] {
		t.Fatal("the change did not dither again")
	}
	drive(m, press("up"))
	if m.focus != len(m.ctrls)-1 {
		t.Fatalf("focus %d after up from the top", m.focus)
	}
	for range 5 {
		drive(m, press("down"))
	}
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
	notPicked := m.compare || m.ctrls[0].value() != pick || m.cur.opts.Dither.Mode.String() != pick
	if notPicked {
		t.Fatalf("after 3: compare %v, dither %s, want %s", m.compare, m.ctrls[0].value(), pick)
	}
}

func TestPreviewVolumeWaits(t *testing.T) {
	m := testPreview(t)
	m.focus = len(m.ctrls) - 1
	vol := m.ctrls[m.focus]
	if vol.name != "volume" {
		t.Fatalf("last control %s", vol.name)
	}
	drive(m, press("right"))
	noPendingVolume := vol.v != 31 || !vol.changed() || !strings.Contains(plain(m), "enter")
	if noPendingVolume {
		t.Fatalf("volume %.0f pending %v:\n%s", vol.v, vol.changed(), plain(m))
	}
}

func TestPreviewCompareBeforeFrames(t *testing.T) {
	m := testPreview(t)
	drive(m, tea.WindowSizeMsg{Width: 200, Height: 30})
	m.compare, m.cmp = true, nil
	if v := plain(m); !strings.Contains(v, "compare") {
		t.Fatalf("%s", v)
	}
}

func TestPreviewStillBusyText(t *testing.T) {
	m := testPreview(t)
	var waits []time.Duration
	m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		waits = append(waits, d)
		return nil
	}
	drive(m, press("right"))
	if !slices.ContainsFunc(waits, func(d time.Duration) bool { return d > 150*time.Millisecond && d < time.Second }) {
		t.Fatalf("no redraw is due after the busy delay: %v", waits)
	}
}

func TestPreviewZoom(t *testing.T) {
	m := testPreview(t)
	drive(m, press("z"))
	p := m.placements()
	wrongZoom := len(p) != 1 || p[0].cols != 83 || p[0].rows != 31 || p[0].crop != image.Rect(358, 209, 441, 271)
	if wrongZoom {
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

func TestPreviewCompareHidesZoom(t *testing.T) {
	m := testPreview(t)
	drive(m, press("z"))
	pan := m.pan
	drive(m, press("c"))
	drive(m, press("L"))
	v := plain(m)
	zoomInGrid := strings.Contains(v, "1:1 at") || strings.Contains(v, " pan") || m.pan != pan
	if zoomInGrid {
		t.Fatalf("zoom shows in the compare grid (pan %v, was %v):\n%s", m.pan, pan, v)
	}
}

// quitting gives testPreview with a context that quit ends.
func quitting(t *testing.T) (m *previewModel, quit func()) {
	t.Helper()
	m = testPreview(t)
	m.ctx, quit = context.WithCancel(t.Context())
	return m, quit
}

func TestPreviewQuitStartsNoJob(t *testing.T) {
	m, quit := quitting(t)
	calls := 0
	m.connect = func() tea.Msg { calls++; return linkMsg{} }
	m.linkErr = errors.New("no display in range")
	cmd := m.send()
	quit()
	if msg := cmd(); calls != 0 || msg != nil {
		t.Fatalf("a connect after the quit: %d calls, message %v; want none", calls, msg)
	}
	m.closeLink()
}

func TestPreviewQuitWaitHasALimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, quit := quitting(t)
		release := make(chan struct{})
		m.sending = true
		cmd := m.onLink(func() tea.Msg { <-release; return sentMsg{} })
		go cmd()
		synctest.Wait()
		quit()
		start := time.Now()
		note := m.stopNote(m.closeLink())
		if d := time.Since(start); d != jobWait || !strings.HasPrefix(note, "Result not known") {
			t.Errorf("a send that does not end: waited %s, %q; want %s and an open result", d, note, jobWait)
		}
		close(release)
	})
}

func TestPreviewQuitWaitsForEachUseOfTheLink(t *testing.T) {
	for name, start := range map[string]func(m *previewModel) tea.Cmd{
		"connect": func(m *previewModel) tea.Cmd {
			sh := m.sh
			m.sh, m.linkErr = nil, errors.New("no display in range")
			m.connect = func() tea.Msg { _, _ = sh.open(m.ctx); return linkMsg{sh: sh} }
			return m.send()
		},
		"send": func(m *previewModel) tea.Cmd { return m.send() },
		"beep": func(m *previewModel) tea.Cmd { return m.key(press("b")) },
		"volume": func(m *previewModel) tea.Cmd {
			m.focus = len(m.ctrls) - 1
			m.ctrl("volume").change(1)
			return m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Step 1: Hold the open of the link until the quit.
			m, quit := quitting(t)
			closes := 0
			previewClosed = func() { closes++ }
			t.Cleanup(func() { previewClosed = nil })
			sh, err := fakePreviewShell(t.Context(), mono, "")
			if err != nil {
				t.Fatal(err)
			}
			opening, opened := make(chan struct{}), false
			sh.open = func(ctx context.Context) (*link, error) {
				close(opening)
				<-ctx.Done()
				time.Sleep(20 * time.Millisecond)
				opened = true
				return nil, ctx.Err()
			}
			m.sh, m.post = sh, func(tea.Msg) {}
			cmd := start(m)
			go cmd()
			<-opening
			// Step 2: Quit. The link closes after the job ended.
			quit()
			m.closeLink()
			if !opened || closes != 1 {
				t.Errorf("the open ended before the close: %v; %d closes, want 1", opened, closes)
			}
		})
	}
}

func TestPreviewCtrlPanicsForAnUnknownName(t *testing.T) {
	m := testPreview(t)
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()
	m.ctrl("none")
}

func TestPreviewRedithersOnlyWithAPanel(t *testing.T) {
	m := newPreview(t.Context(), "", image.NewGray(image.Rect(0, 0, 4, 4)), false, false)
	var waits []time.Duration
	m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		waits = append(waits, d)
		return nil
	}
	if m.redither(); m.gen != 0 || len(waits) != 0 {
		t.Fatalf("before the panel is known: generation %d, waits %v", m.gen, waits)
	}
	m.t.Width = 800
	m.redither()
	noDebounce := m.gen != 1 || len(waits) == 0 || waits[0] != 90*time.Millisecond
	if noDebounce {
		t.Fatalf("with a panel: generation %d, waits %v; want 1 and 90ms first", m.gen, waits)
	}
}

func TestPreviewStartsNoActionWithoutAFreeLink(t *testing.T) {
	m := testPreview(t)
	run := func() bool { return m.withLink("x", nil, nil, "") != nil }
	if run() {
		t.Error("an action started with no link")
	}
	m.sh = &shell{}
	m.sending = true
	if run() {
		t.Error("an action started during a send")
	}
	m.sending = false
	if !run() || !m.acting {
		t.Fatal("no action on a free link")
	}
	if run() {
		t.Error("a second action started while one runs")
	}
}

func TestPreviewSpinsAfter150ms(t *testing.T) {
	m := testPreview(t)
	for _, c := range []struct {
		busy time.Time
		want bool
	}{{time.Time{}, false}, {time.Now().Add(-100 * time.Millisecond), false}, {time.Now().Add(-200 * time.Millisecond), true}} {
		if m.busy = c.busy; m.spinning() != c.want {
			t.Errorf("busy since %v: spinning %v, want %v", time.Since(c.busy), !c.want, c.want)
		}
	}
}

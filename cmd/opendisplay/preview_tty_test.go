//go:build unix

package main

// These tests run the real program on a pseudo-terminal (tuitest) with a
// fake display. The test binary starts itself as the program: TestMain sees
// OD_TUI_FAKE and runs the CLI instead of the tests.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
	"github.com/charmbracelet/x/ansi/kitty"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/palettes"
)

func TestMain(m *testing.M) {
	if spec := os.Getenv("OD_TUI_FAKE"); spec != "" {
		os.Exit(previewChild(spec))
	}
	os.Exit(m.Run())
}

// previewChild runs the CLI on the fake display that spec names: "SCHEME WxH",
// or "fail:TEXT" for a display that does not connect.
func previewChild(spec string) int {
	previewShell = func(ctx context.Context, _ *devFlags) (*shell, error) {
		if msg, ok := strings.CutPrefix(spec, "fail:"); ok {
			return nil, errors.New(msg)
		}
		var p panel
		if _, err := fmt.Sscanf(spec, "%d %dx%d", &p.scheme, &p.w, &p.h); err != nil {
			return nil, err
		}
		return fakePreviewShell(ctx, p, os.Getenv("OD_TUI_SENT"))
	}
	return run(context.Background(), os.Args[1:])
}

// startPreview runs "preview -image blocks -no-motion img" on fake.
func startPreview(t *testing.T, fake string, cols, rows int, img string, opts ...tuitest.Option) *tuitest.Terminal {
	t.Helper()
	return startPreviewMode(t, "blocks", fake, cols, rows, img, opts...)
}

// startPreviewMode runs "preview -image mode -no-motion img" on fake.
func startPreviewMode(t *testing.T, mode, fake string, cols, rows int, img string, opts ...tuitest.Option) *tuitest.Terminal {
	t.Helper()
	opts = append([]tuitest.Option{
		tuitest.WithSize(cols, rows),
		tuitest.WithEnv("OD_TUI_FAKE="+fake, "XDG_RUNTIME_DIR="+t.TempDir(),
			"OD_TUI_SENT="+filepath.Join(t.TempDir(), "sent.bin")),
	}, opts...)
	return tuitest.StartT(t, []string{os.Args[0], "preview", "-image", mode, "-no-motion", img}, opts...)
}

// lockedBuffer keeps what the program writes; the output pump writes from its own goroutine.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// kittyIDs reads the kitty graphics commands in out: the ids it sends, and
// the ids it deletes by id while the alt screen is active. Each screen has
// its own image store (kitty spec, Ghostty), so a delete written after the
// alt screen exit does not free an image that the preview sent.
func kittyIDs(out string) (sent, deleted map[string]bool) {
	sent, deleted = map[string]bool{}, map[string]bool{}
	alt := false
	for _, m := range regexp.MustCompile(`\x1b\[\?1049([hl])|\x1b_G([^;\x1b]*)`).FindAllStringSubmatch(out, -1) {
		if m[1] != "" {
			alt = m[1] == "h"
			continue
		}
		keys := map[string]string{}
		for _, kv := range strings.Split(m[2], ",") {
			k, v, _ := strings.Cut(kv, "=")
			keys[k] = v
		}
		switch {
		case keys["a"] == "T" && keys["i"] != "":
			sent[keys["i"]] = true
		case keys["a"] == "d" && keys["d"] == "I" && alt:
			deleted[keys["i"]] = true
		}
	}
	return sent, deleted
}

// ready waits for the first frame: the display is linked and the area shows no wait text.
func ready(t *testing.T, term *tuitest.Terminal) {
	t.Helper()
	err := term.WaitForStable(func(s tuitest.Screen) bool {
		txt := s.Text()
		return strings.Contains(txt, "OD000000") && !strings.Contains(txt, "waiting for the display") &&
			!strings.Contains(txt, "dithering")
	}, 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
}

// quit presses q and checks a clean exit.
func quit(t *testing.T, term *tuitest.Terminal) {
	t.Helper()
	if err := term.SendKeys("q"); err != nil {
		t.Fatal(err)
	}
	code, err := term.WaitExit(10 * time.Second)
	if err != nil || code != 0 {
		t.Fatalf("exit %d, %v\n%s", code, err, term.Snapshot())
	}
	if st := term.TermState(); st.Dirty() {
		t.Fatalf("the terminal is not restored: %s", st.Describe())
	}
}

var mono = panel{0, 800, 480}

// Colour levels of the terminal.
var levels = []struct {
	name string
	opts []tuitest.Option
}{
	{"truecolor", []tuitest.Option{tuitest.WithTrueColor()}},
	{"256", nil}, // TERM=xterm-256color
	{"16", []tuitest.Option{tuitest.WithTerm("xterm")}},
	{"nocolor", []tuitest.Option{tuitest.WithEnv("NO_COLOR=1")}},
}

// Golden screens: the mono panel at four window sizes and four colour
// levels, and every colour scheme.
func TestPreviewScreens(t *testing.T) {
	type tc struct {
		name       string
		p          panel
		cols, rows int
		opts       []tuitest.Option
	}
	var cases []tc
	for _, sz := range [][2]int{{64, 14}, {80, 24}, {120, 36}, {200, 60}} {
		cases = append(cases, tc{fmt.Sprintf("mono-%dx%d", sz[0], sz[1]), mono, sz[0], sz[1], levels[0].opts})
	}
	for _, l := range levels[1:] {
		cases = append(cases, tc{"mono-120x36-" + l.name, mono, 120, 36, l.opts})
	}
	for _, s := range []struct {
		name   string
		scheme int
	}{{"bwr", 1}, {"bwy", 2}, {"bwry", 3}, {"bwgbry", 4}, {"gray4", 5}, {"gray16", 6}, {"seven", 7}, {"bwgbry-split", 8}} {
		cases = append(cases, tc{s.name, panel{s.scheme, 800, 480}, 120, 36, levels[0].opts})
	}
	for _, l := range levels[1:] {
		cases = append(cases, tc{"bwry-" + l.name, panel{3, 800, 480}, 120, 36, l.opts})
	}
	cases = append(cases,
		tc{"tag-bwr-296x128", panel{1, 296, 128}, 120, 36, levels[0].opts},
		tc{"portrait-mono-480x800", panel{0, 480, 800}, 120, 36, levels[0].opts},
	)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			term := startPreview(t, c.p.String(), c.cols, c.rows, stripes(t, c.p, "stripes.png"), c.opts...)
			ready(t, term)
			term.AssertGoldenStyled(t, "preview-"+c.name)
			quit(t, term)
		})
	}
}

// The frame the fake display gets is the frame that Prepare makes:
// the screen and the panel agree.
func TestPreviewSendsThePreparedFrame(t *testing.T) {
	img := stripes(t, mono, "stripes.png")
	sent := filepath.Join(t.TempDir(), "sent.bin")
	term := startPreview(t, mono.String(), 120, 36, img, tuitest.WithEnv("OD_TUI_SENT="+sent))
	ready(t, term)
	if err := term.SendKeys("s"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("Full refresh in", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(sent)
	if err != nil {
		t.Fatal(err)
	}
	src, err := decodeImage(img)
	if err != nil {
		t.Fatal(err)
	}
	m := newPreview(context.Background(), "", src, false, false)
	want, _, err := opendisplay.Prepare(src, mono.target(t), m.options())
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("the display got %d bytes that differ from the %d prepared bytes", len(got), len(want))
	}
	quit(t, term)
}

// The volume waits for enter, then writes the config and restarts the display.
func TestPreviewVolumeOnTerminal(t *testing.T) {
	term := startPreview(t, mono.String(), 120, 36, stripes(t, mono, "s.png"))
	ready(t, term)
	if err := term.SendKeys(tuitest.Up, tuitest.Left); err != nil { // up wraps to the volume, at its maximum
		t.Fatal(err)
	}
	if err := term.WaitForText("enter set volume", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := term.SendKeys(tuitest.Enter); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("The display restarts.", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	quit(t, term)
}

// A display that does not connect: the error shows, the program quits
// clean, and the shell gets the full error and exit code 1.
func TestPreviewLinkError(t *testing.T) {
	term := startPreview(t, "fail:no display in range", 120, 36, stripes(t, mono, "s.png"))
	if err := term.WaitForText("not connected: no display in range", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	term.AssertGoldenStyled(t, "preview-link-error")
	quitWith(t, term, 1, "error: no display in range")
}

// quitWith presses q and checks a clean exit with code, and text on the screen after it.
func quitWith(t *testing.T, term *tuitest.Terminal, code int, text string) {
	t.Helper()
	if err := term.SendKeys("q"); err != nil {
		t.Fatal(err)
	}
	got, err := term.WaitExit(10 * time.Second)
	if err != nil || got != code {
		t.Fatalf("exit %d, %v; want %d\n%s", got, err, code, term.Snapshot())
	}
	if st := term.TermState(); st.Dirty() {
		t.Fatalf("the terminal is not restored: %s", st.Describe())
	}
	if err := term.WaitForText(text, 5*time.Second); err != nil {
		t.Fatal(err)
	}
}

// Worst-case values that a real user can give: each one through the same
// boundary as real data (the file name, the display config, the link error).
func TestPreviewWorstCase(t *testing.T) {
	longErr := "scan: no display in range after 5 s; is Bluetooth on? (org.bluez.Error.NotReady: Resource Not Ready)"
	cases := []struct {
		name, fake, file string
		cols, rows       int
		keys             []any
		wait             string // text that shows the case is on screen
		want, not        []string
	}{
		// A camera file name: the header must still name the display and the panel.
		{"long file name", mono.String(), "IMG_20250914_183022_HDR_portrait_edited_edited_final_v12.png", 64, 14, nil,
			"OD000000", []string{"IMG_2", "v12.png", "800 × 480"}, nil},
		// Linux allows a newline and a tab in a file name; the header is one row.
		{"control characters in the file name", mono.String(), "line one\nline\ttwo.png", 80, 24, nil,
			"OD000000", []string{"line one?line?two.png"}, nil},
		// The start of a long error says what is wrong; the end is the detail.
		{"long link error", "fail:" + longErr, "a.png", 64, 14, nil,
			"not connected", []string{"not connected: scan: no display"}, []string{"Resource Not Ready)"}},
		// A config with no panel size: an error, not an empty screen.
		{"panel of 0 x 0", panel{0, 0, 0}.String(), "a.png", 120, 36, nil,
			"(any key)", []string{"0x0"}, nil},
		// Compare at the smallest window: a label stays under its frame.
		{"compare labels at 64 columns", mono.String(), "a.png", 64, 14, []any{"c"},
			"1 burkes", []string{"2 floyd_ste…"}, []string{"floyd_steinberg"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			term := startPreview(t, c.fake, c.cols, c.rows, stripes(t, mono, c.file))
			if c.keys != nil {
				ready(t, term)
				if err := term.SendKeys(c.keys...); err != nil {
					t.Fatal(err)
				}
			}
			err := term.WaitForStable(func(s tuitest.Screen) bool { return strings.Contains(s.Text(), c.wait) }, 15*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			txt := term.Screen().Text()
			for _, w := range c.want {
				if !strings.Contains(txt, w) {
					t.Errorf("no %q on screen", w)
				}
			}
			for _, n := range c.not {
				if strings.Contains(txt, n) {
					t.Errorf("%q on screen", n)
				}
			}
			if t.Failed() {
				t.Logf("screen:\n%s", txt)
			}
		})
	}
}

// The window shrinks below the minimum and grows again.
func TestPreviewResize(t *testing.T) {
	term := startPreview(t, mono.String(), 120, 36, stripes(t, mono, "stripes.png"), tuitest.WithTrueColor())
	ready(t, term)
	for _, sz := range [][2]int{{63, 30}, {40, 10}, {1, 1}} {
		if err := term.Resize(sz[0], sz[1]); err != nil {
			t.Fatal(err)
		}
		err := term.WaitForDesc("the request for a larger window", func(s tuitest.Screen) bool {
			return strings.HasPrefix(s.Line(0), "Make the window larger"[:min(sz[0], 22)])
		}, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := term.Resize(120, 36); err != nil {
		t.Fatal(err)
	}
	ready(t, term)
	term.AssertGoldenStyled(t, "preview-mono-120x36") // the same screen as before the resize
	quit(t, term)
}

// Compare mode shows four labelled frames.
func TestPreviewCompareOnTerminal(t *testing.T) {
	term := startPreview(t, mono.String(), 200, 60, stripes(t, mono, "s.png"))
	ready(t, term)
	if err := term.SendKeys("c"); err != nil {
		t.Fatal(err)
	}
	err := term.WaitForStable(func(s tuitest.Screen) bool {
		return strings.Contains(s.Text(), "4 ordered") && !strings.Contains(s.Text(), "dithering")
	}, 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	term.AssertGoldenStyled(t, "preview-compare-200x60")
	quit(t, term)
}

// keyBytes reports the bytes the program writes for each key, with no motion.
// A move of the focus redraws two rows; it must not redraw the screen.
func TestPreviewKeyBytes(t *testing.T) {
	term := startPreview(t, mono.String(), 120, 36, stripes(t, mono, "s.png"))
	ready(t, term)
	for _, k := range []struct {
		name string
		key  any
		max  int64
	}{
		{"down", tuitest.Down, 600},
		{"up", tuitest.Up, 600},
		{"right on dither", tuitest.Right, 0},
		{"left on dither", tuitest.Left, 0},
	} {
		before, _ := term.Progress()
		if err := term.SendKeys(k.key); err != nil {
			t.Fatal(err)
		}
		if err := term.WaitForOutput(5 * time.Second); err != nil {
			t.Fatal(err)
		}
		ready(t, term)
		after, _ := term.Progress()
		t.Logf("%s: %d bytes", k.name, after-before)
		if k.max > 0 && after-before > k.max {
			t.Errorf("%s: %d bytes, want %d at most", k.name, after-before, k.max)
		}
	}
	quit(t, term)
}

// Every kitty image the program sends is deleted again by its id, on the
// alt screen: when its frame goes out of use, or on quit. The kitty spec
// says that a delete of all placements (d=A) does not reach the virtual
// placements of Unicode placeholders, so only a delete by id frees them.
func TestPreviewKittyFreesImages(t *testing.T) {
	var out lockedBuffer
	term := startPreviewMode(t, "kitty", mono.String(), 120, 36, stripes(t, mono, "s.png"),
		tuitest.WithOutputMirror(&out))
	ready(t, term)
	for _, k := range []any{tuitest.Right, tuitest.Right, "c", "c"} { // two dither modes, compare on and off
		sent, _ := kittyIDs(out.String())
		if err := term.SendKeys(k); err != nil {
			t.Fatal(err)
		}
		err := term.WaitForDesc("a new kitty image", func(tuitest.Screen) bool {
			now, _ := kittyIDs(out.String())
			return len(now) > len(sent)
		}, 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		ready(t, term)
	}
	quit(t, term)
	sent, deleted := kittyIDs(out.String())
	if len(sent) < 4 {
		t.Fatalf("%d images sent, want 4 or more", len(sent))
	}
	for id := range sent {
		if !deleted[id] {
			t.Errorf("image %s is never deleted by its id", id)
		}
	}
}

// Kitty cells carry the image id in a 256-colour code. A terminal with
// fewer colours loses the id, so the preview draws text there.
func TestPreviewKittyNeeds256Colours(t *testing.T) {
	for _, l := range levels {
		t.Run(l.name, func(t *testing.T) {
			var out lockedBuffer
			term := startPreviewMode(t, "kitty", mono.String(), 120, 36, stripes(t, mono, "s.png"),
				append(l.opts, tuitest.WithOutputMirror(&out))...)
			ready(t, term)
			quit(t, term)
			want := l.name == "truecolor" || l.name == "256"
			if got := strings.ContainsRune(out.String(), kitty.Placeholder); got != want {
				t.Fatalf("kitty placeholders at %s colours: %v, want %v", l.name, got, want)
			}
		})
	}
}

// With no colour, the image shows as shade glyphs, not as a field of half blocks.
func TestPreviewNoColorDrawsShades(t *testing.T) {
	term := startPreview(t, mono.String(), 120, 36, stripes(t, mono, "s.png"), tuitest.WithEnv("NO_COLOR=1"))
	ready(t, term)
	if txt := term.Screen().Text(); strings.Contains(txt, "▀") || !strings.Contains(txt, "█") {
		t.Fatalf("no shade image:\n%s", txt)
	}
	quit(t, term)
}

// At the smallest window, with a volume change pending, the hints still show how to quit.
func TestPreviewHintsKeepQuit(t *testing.T) {
	term := startPreview(t, mono.String(), 64, 14, stripes(t, mono, "s.png"))
	ready(t, term)
	if err := term.SendKeys(tuitest.Up, tuitest.Left); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("enter", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if last := term.Screen().Line(13); !strings.Contains(last, "q quit") {
		t.Fatalf("hints %q have no q quit", last)
	}
	quit(t, term)
}

// Input the program did not ask for must not crash it: a terminal or a
// paste can send a CSI sequence with more parameters than the parser keeps.
// x/ansi v0.11.9 panicked on 33 or more (found by tuitest fuzz).
func TestPreviewSurvivesLongCSI(t *testing.T) {
	term := startPreview(t, mono.String(), 80, 24, stripes(t, mono, "s.png"))
	ready(t, term)
	if err := term.Type("\x1b[" + strings.Repeat("1;", 37)); err != nil {
		t.Fatal(err)
	}
	quit(t, term)
}

// At 1x1 the screen shows one cell, so keys change nothing on it; the
// program still answers once the window grows (tuitest fuzz took the
// silence for a hang).
func TestPreviewAnswersAfterTinyWindow(t *testing.T) {
	term := startPreview(t, mono.String(), 80, 24, stripes(t, mono, "s.png"), tuitest.WithEnv("NO_COLOR=1"))
	ready(t, term)
	if err := term.Resize(1, 1); err != nil {
		t.Fatal(err)
	}
	if err := term.SendKeys("h", "n", tuitest.Insert); err != nil {
		t.Fatal(err)
	}
	if err := term.Resize(80, 24); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("‹ dizzy ›", 5*time.Second); err != nil { // h wraps the dither to the last mode
		t.Fatal(err)
	}
	quit(t, term)
}

// Text cells show only the inks of the panel: the dither the panel gets,
// not a blend that it cannot show.
func TestPreviewDrawsOnlyPanelInks(t *testing.T) {
	bwry := panel{3, 800, 480}
	tg := bwry.target(t)
	pal, err := palettes.ForDisplay(tg.PanelIC, bwry.scheme, true)
	if err != nil {
		t.Fatal(err)
	}
	inks := map[[3]uint8]bool{}
	for _, c := range pal.Preview() {
		r, g, b, _ := c.RGBA()
		inks[[3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}] = true
	}
	photo, err := filepath.Abs("../../testdata/bench/photo.png")
	if err != nil {
		t.Fatal(err)
	}
	for _, keys := range [][]any{nil, {"z"}} {
		term := startPreview(t, bwry.String(), 120, 36, photo, tuitest.WithTrueColor())
		ready(t, term)
		if keys != nil {
			if err := term.SendKeys(keys...); err != nil {
				t.Fatal(err)
			}
			if err := term.WaitForText("1:1", 5*time.Second); err != nil {
				t.Fatal(err)
			}
			ready(t, term)
		}
		s, bad, n := term.Screen(), 0, 0
		for row := 2; row < 33; row++ {
			for col := range 83 { // the image area
				for _, c := range []tuitest.Color{s.Cell(col, row).Fg, s.Cell(col, row).Bg} {
					if c.Kind != tuitest.ColorRGB {
						continue
					}
					n++
					if !inks[[3]uint8{c.R, c.G, c.B}] {
						bad++
					}
				}
			}
		}
		if n == 0 || bad > 0 {
			t.Errorf("keys %v: %d of %d cell colours are not panel inks", keys, bad, n)
		}
		quit(t, term)
	}
}

// The zoom on the real terminal: 1:1 pixels from the middle of the frame,
// where the black and the white stripe meet; L pans right.
func TestPreviewZoomOnTerminal(t *testing.T) {
	term := startPreview(t, mono.String(), 120, 36, stripes(t, mono, "stripes.png"), tuitest.WithTrueColor())
	ready(t, term)
	for _, k := range []struct{ key, wait string }{{"z", "1:1 at 358,209"}, {"L", "1:1 at 378,209"}} {
		if err := term.SendKeys(k.key); err != nil {
			t.Fatal(err)
		}
		if err := term.WaitForStable(func(s tuitest.Screen) bool { return strings.Contains(s.Text(), k.wait) }, 5*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	term.AssertGoldenStyled(t, "preview-zoom-120x36")
	quit(t, term)
}

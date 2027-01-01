//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
	"github.com/charmbracelet/x/ansi/kitty"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/palettes"
	"github.com/cr2007/go-opendisplay/protocol"
)

func TestMain(m *testing.M) {
	if os.Getenv("OD_CLI") != "" {
		main()
	}
	if spec := os.Getenv("OD_TUI_FAKE"); spec != "" {
		exit(previewChild(spec))
	}
	if signal.Ignored(syscall.SIGHUP) {
		signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
	}
	os.Exit(m.Run())
}

// previewChild runs the CLI with a fake display that spec names: "fail:MSG", "late:MSG" (only the
// first connect fails), "bt:MSG", "slow:FILE", "late-slow:FILE" (both), "hold:start", "hold:end" or "hold:close" (the data
// goes on when the link starts to close), or a panel as "SCHEME WxH".
func previewChild(spec string) int {
	connects := 0
	previewShell = func(ctx context.Context, _ *devFlags) (*shell, error) {
		connects++
		if msg, ok := strings.CutPrefix(spec, "fail:"); ok {
			return nil, errors.New(msg)
		}
		if msg, ok := strings.CutPrefix(spec, "late:"); ok {
			if connects == 1 {
				return nil, errors.New(msg)
			}
			return fakePreviewShell(ctx, mono, "")
		}
		if msg, ok := strings.CutPrefix(spec, "bt:"); ok {
			return nil, bluetoothErr(msg)
		}
		if at, ok := strings.CutPrefix(spec, "hold:"); ok {
			previewHold = map[string]uint16{"start": protocol.CmdDirectWriteStart, "end": protocol.CmdDirectWriteEnd}[at]
			if at == "close" {
				previewHold, previewDrop = protocol.CmdDirectWriteData, protocol.CmdDirectWriteEnd
			}
			return fakePreviewShell(ctx, mono, "")
		}
		file, slowLater := strings.CutPrefix(spec, "late-slow:")
		if slowLater && connects == 1 {
			return nil, errors.New("no display in range")
		}
		if name, ok := strings.CutPrefix(spec, "slow:"); ok {
			file = name
		}
		if slowLater || strings.HasPrefix(spec, "slow:") {
			time.Sleep(time.Second)
			previewClosed = func() { _ = os.WriteFile(file, nil, 0o600) }
			return fakePreviewShell(ctx, mono, "")
		}
		var p panel
		if _, err := fmt.Sscanf(spec, "%d %dx%d", &p.scheme, &p.w, &p.h); err != nil {
			return nil, err
		}
		return fakePreviewShell(ctx, p, os.Getenv("OD_TUI_SENT"))
	}
	return run(stopContext(), os.Args[1:])
}

// startPreview starts preview of img with text blocks on the fake display fake.
func startPreview(t *testing.T, fake string, cols, rows int, img string, opts ...tuitest.Option) *tuitest.Terminal {
	t.Helper()
	return startPreviewMode(t, "blocks", fake, cols, rows, img, opts...)
}

func startPreviewMode(t *testing.T, mode, fake string, cols, rows int, img string, opts ...tuitest.Option) *tuitest.Terminal {
	t.Helper()
	opts = append([]tuitest.Option{
		tuitest.WithSize(cols, rows),
		tuitest.WithEnv("OD_TUI_FAKE="+fake, "XDG_RUNTIME_DIR="+t.TempDir(),
			"OD_TUI_SENT="+filepath.Join(t.TempDir(), "sent.bin")),
	}, opts...)
	return tuitest.StartT(t, []string{os.Args[0], "preview", "-image", mode, "-no-motion", img}, opts...)
}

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

// kittyIDs gives the kitty image IDs that out sends and those that it deletes
// in the alt screen.
func kittyIDs(out string) (sent, deleted map[string]bool) {
	sent, deleted = map[string]bool{}, map[string]bool{}
	alt := false
	for _, m := range regexp.MustCompile(`\x1b\[\?1049([hl])|\x1b_G([^;\x1b]*)`).FindAllStringSubmatch(out, -1) {
		if m[1] != "" {
			alt = m[1] == "h"
			continue
		}
		keys := map[string]string{}
		for kv := range strings.SplitSeq(m[2], ",") {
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

// ready waits until preview shows the display and no dither runs.
func ready(t *testing.T, term *tuitest.Terminal) {
	t.Helper()
	err := term.WaitForStable(func(s tuitest.Screen) bool {
		txt := s.Text()
		return strings.Contains(txt, "OD000000") && !strings.Contains(txt, "waiting for the display") &&
			!strings.Contains(txt, "dithering")
	}, slow*20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
}

func quit(t *testing.T, term *tuitest.Terminal) {
	t.Helper()
	quitWith(t, term, 0, "")
}

var levels = []struct {
	name string
	opts []tuitest.Option
}{
	{"truecolor", []tuitest.Option{tuitest.WithTrueColor()}},
	{"256", nil},
	{"16", []tuitest.Option{tuitest.WithTerm("xterm")}},
	{"nocolor", []tuitest.Option{tuitest.WithEnv("NO_COLOR=1")}},
}

func TestPreviewScreens(t *testing.T) {
	t.Parallel()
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
	for _, s := range []struct {
		name   string
		scheme int
	}{{"bwry", 3}, {"gray16", 6}, {"seven", 7}} {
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

func TestPreviewSendsThePreparedFrame(t *testing.T) {
	t.Parallel()
	img := stripes(t, mono, "stripes.png")
	sent := filepath.Join(t.TempDir(), "sent.bin")
	term := startPreview(t, mono.String(), 120, 36, img, tuitest.WithEnv("OD_TUI_SENT="+sent))
	ready(t, term)
	if err := term.SendKeys("s"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("Full refresh in", slow*10*time.Second); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(sent)
	if err != nil {
		t.Fatal(err)
	}
	src, _, err := decodeImage(t.Context(), img)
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

func TestPreviewQuitDuringASendSaysTheResult(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ hold, stage, line string }{
		{"start", "sending", "The send was stopped. The display keeps its old image."},
		{"end", "refreshing", "Result not known: the display may show the new image."},
		{"close", "sending", "Result not known: the display may show the new image."},
	} {
		t.Run(c.hold, func(t *testing.T) {
			t.Parallel()
			term := startPreview(t, "hold:"+c.hold, 120, 36, stripes(t, mono, "s.png"))
			ready(t, term)
			if err := term.SendKeys("s"); err != nil {
				t.Fatal(err)
			}
			if err := term.WaitForText(c.stage, slow*10*time.Second); err != nil {
				t.Fatal(err)
			}
			quitWith(t, term, 0, c.line)
		})
	}
}

func TestPreviewVolumeOnTerminal(t *testing.T) {
	t.Parallel()
	term := startPreview(t, mono.String(), 120, 36, stripes(t, mono, "s.png"))
	ready(t, term)
	if err := term.SendKeys(tuitest.Up, tuitest.Left); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("enter set volume", slow*20*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := term.SendKeys(tuitest.Enter); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("Volume 49%.", slow*20*time.Second); err != nil {
		t.Fatal(err)
	}
	quit(t, term)
}

func TestPreviewLinkError(t *testing.T) {
	t.Parallel()
	term := startPreview(t, "fail:no display in range", 120, 36, stripes(t, mono, "s.png"))
	if err := term.WaitForText("no display in range", slow*20*time.Second); err != nil {
		t.Fatal(err)
	}
	term.AssertGoldenStyled(t, "preview-link-error")
	quitWith(t, term, 1, "error: no display in range")
}

func TestPreviewLinkHintBeforeQuit(t *testing.T) {
	t.Parallel()
	term := startPreview(t, "bt:"+blueZNotReady, 64, 14, stripes(t, mono, "s.png"))
	want := squash("hint: " + hint(bluetoothErr(blueZNotReady)))
	err := term.WaitForStable(func(s tuitest.Screen) bool { return strings.Contains(squash(s.Text()), want) }, slow*20*time.Second)
	if err != nil {
		t.Fatalf("%v\n%s", err, term.Screen().Text())
	}
	quitWith(t, term, 1, "error: cannot use Bluetooth")
}

func TestPreviewConnectsAgainInTheTerminal(t *testing.T) {
	t.Parallel()
	term := startPreview(t, "late:no display in range", 120, 36, stripes(t, mono, "s.png"))
	if err := term.WaitForText("s connect", slow*10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := term.SendKeys("s"); err != nil {
		t.Fatal(err)
	}
	ready(t, term)
	if txt := term.Screen().Text(); !strings.Contains(txt, "s send") || strings.Contains(txt, "not connected") {
		t.Errorf("screen after the second connect:\n%s", txt)
	}
	quit(t, term)
}

func TestPreviewQuitDuringConnectClosesLink(t *testing.T) {
	t.Parallel()
	for _, spec := range []string{"slow:", "late-slow:"} {
		t.Run(spec, func(t *testing.T) {
			t.Parallel()
			closed := filepath.Join(t.TempDir(), "closed")
			term := startPreview(t, spec+closed, 120, 36, stripes(t, mono, "s.png"))
			if spec == "late-slow:" {
				if err := term.WaitForText("s connect", slow*10*time.Second); err != nil {
					t.Fatal(err)
				}
				if err := term.SendKeys("s"); err != nil {
					t.Fatal(err)
				}
			}
			if err := term.WaitForText("waiting for the display", slow*10*time.Second); err != nil {
				t.Fatal(err)
			}
			quit(t, term)
			if _, err := os.Stat(closed); err != nil {
				t.Errorf("the link opened during the quit was not closed: %v", err)
			}
		})
	}
}

func TestPreviewCtrlCShowsTheLinkClose(t *testing.T) {
	t.Parallel()
	// Step 1: Quit a preview on a link with Ctrl-C.
	var out lockedBuffer
	term := startPreview(t, mono.String(), 120, 36, stripes(t, mono, "s.png"), tuitest.WithOutputMirror(&out))
	ready(t, term)
	if err := term.SendKeys(tuitest.Ctrl('c')); err != nil {
		t.Fatal(err)
	}
	if code, err := term.WaitExit(slow * 10 * time.Second); err != nil || code != 0 {
		t.Fatalf("exit %d, %v; want 0\n%s", code, err, term.Snapshot())
	}
	// Step 2: After the alt screen ends, a status line names the link close.
	raw := out.String()
	left := strings.LastIndex(raw, "\x1b[?1049l")
	if shown := strings.LastIndex(raw, "closing the link to the display"); shown < left {
		t.Errorf("no status line about the link close after the alt screen ends:\n%q", raw[max(0, left):])
	}
}

func TestPreviewSIGTERMRestoresTheTerminal(t *testing.T) {
	t.Parallel()
	term := startPreview(t, mono.String(), 120, 36, stripes(t, mono, "s.png"))
	ready(t, term)
	if err := syscall.Kill(term.Pid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if _, err := term.WaitExit(slow * 10 * time.Second); err != nil {
		t.Fatalf("%v\n%s", err, term.Snapshot())
	}
	if end, _ := term.ExitStatus(); !end.Signaled || end.Signal != syscall.SIGTERM {
		t.Fatalf("%v, want the end by SIGTERM\n%s", end, term.Snapshot())
	}
	if st := term.TermState(); st.Dirty() {
		t.Fatalf("the terminal is not restored: %s", st.Describe())
	}
}

func quitWith(t *testing.T, term *tuitest.Terminal, code int, text string) {
	t.Helper()
	if err := term.SendKeys("q"); err != nil {
		t.Fatal(err)
	}
	got, err := term.WaitExit(slow * 10 * time.Second)
	if err != nil || got != code {
		t.Fatalf("exit %d, %v; want %d\n%s", got, err, code, term.Snapshot())
	}
	if st := term.TermState(); st.Dirty() {
		t.Fatalf("the terminal is not restored: %s", st.Describe())
	}
	if err := term.WaitForText(text, slow*20*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestPreviewWorstCase(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, fake, file string
		cols, rows       int
		keys             []any
		wait             string
		want, not        []string
	}{
		{"long file name", mono.String(), "IMG_20250914_183022_HDR_portrait_edited_edited_final_v12.png", 64, 14, nil,
			"OD000000", []string{"IMG_2", "v12.png", "800 × 480"}, nil},
		{"control characters in the file name", mono.String(), "line one\nline\ttwo.png", 80, 24, nil,
			"OD000000", []string{"line one?line?two.png"}, nil},
		{"direction character in the file name", mono.String(), "photo\u202egnp.png", 80, 24, nil,
			"OD000000", []string{"photo?gnp.png"}, nil},
		{"long link error", "fail:" + blueZNotReady, "a.png", 64, 14, nil,
			"not connected", []string{"not connected", "scan: no display"}, []string{"Resource Not Ready)"}},
		{"panel of 0 x 0", panel{0, 0, 0}.String(), "a.png", 120, 36, nil,
			"(any key)", []string{"0x0"}, nil},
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
			err := term.WaitForStable(func(s tuitest.Screen) bool { return strings.Contains(s.Text(), c.wait) }, slow*20*time.Second)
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

func TestPreviewResize(t *testing.T) {
	t.Parallel()
	term := startPreview(t, mono.String(), 120, 36, stripes(t, mono, "stripes.png"), tuitest.WithTrueColor())
	ready(t, term)
	for _, sz := range [][2]int{{63, 30}, {40, 10}, {1, 1}} {
		if err := term.Resize(sz[0], sz[1]); err != nil {
			t.Fatal(err)
		}
		err := term.WaitForDesc("the request for a larger window", func(s tuitest.Screen) bool {
			return strings.HasPrefix(s.Line(0), "Make the window larger"[:min(sz[0], 22)])
		}, slow*20*time.Second)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := term.Resize(120, 36); err != nil {
		t.Fatal(err)
	}
	ready(t, term)
	term.AssertGoldenStyled(t, "preview-mono-120x36")
	quit(t, term)
}

func TestPreviewCompareOnTerminal(t *testing.T) {
	t.Parallel()
	term := startPreview(t, mono.String(), 200, 60, stripes(t, mono, "s.png"))
	ready(t, term)
	if err := term.SendKeys("c"); err != nil {
		t.Fatal(err)
	}
	err := term.WaitForStable(func(s tuitest.Screen) bool {
		return strings.Contains(s.Text(), "4 ordered") && !strings.Contains(s.Text(), "dithering")
	}, slow*20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	term.AssertGoldenStyled(t, "preview-compare-200x60")
	quit(t, term)
}

func TestPreviewKeyBytes(t *testing.T) {
	t.Parallel()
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
		if err := term.WaitForOutput(slow * 20 * time.Second); err != nil {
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

func TestPreviewKittyFreesImages(t *testing.T) {
	t.Parallel()
	var out lockedBuffer
	term := startPreviewMode(t, "kitty", mono.String(), 120, 36, stripes(t, mono, "s.png"),
		tuitest.WithOutputMirror(&out))
	ready(t, term)
	for _, k := range []any{tuitest.Right, tuitest.Right, "c", "c"} {
		sent, _ := kittyIDs(out.String())
		if err := term.SendKeys(k); err != nil {
			t.Fatal(err)
		}
		err := term.WaitForDesc("a new kitty image", func(tuitest.Screen) bool {
			now, _ := kittyIDs(out.String())
			return len(now) > len(sent)
		}, slow*20*time.Second)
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

func TestPreviewKittyNeeds256Colours(t *testing.T) {
	t.Parallel()
	for _, l := range levels {
		t.Run(l.name, func(t *testing.T) {
			t.Parallel()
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

func TestPreviewHintsKeepQuit(t *testing.T) {
	t.Parallel()
	term := startPreview(t, mono.String(), 64, 14, stripes(t, mono, "s.png"))
	ready(t, term)
	if err := term.SendKeys(tuitest.Up, tuitest.Left); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("enter", slow*20*time.Second); err != nil {
		t.Fatal(err)
	}
	if last := term.Screen().Line(13); !strings.Contains(last, "q quit") {
		t.Fatalf("hints %q have no q quit", last)
	}
	quit(t, term)
}

func TestPreviewSurvivesLongCSI(t *testing.T) {
	t.Parallel()
	term := startPreview(t, mono.String(), 80, 24, stripes(t, mono, "s.png"))
	ready(t, term)
	if err := term.Type("\x1b[" + strings.Repeat("1;", 37)); err != nil {
		t.Fatal(err)
	}
	quit(t, term)
}

func TestPreviewAnswersAfterTinyWindow(t *testing.T) {
	t.Parallel()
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
	if err := term.WaitForText("‹ dizzy ›", slow*20*time.Second); err != nil {
		t.Fatal(err)
	}
	quit(t, term)
}

func TestPreviewDrawsOnlyPanelInks(t *testing.T) {
	t.Parallel()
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
	// Step 1: read the photo here too, because the Go test cache does not see the reads of a child.
	if _, err := os.Stat(photo); err != nil {
		t.Fatal(err)
	}
	term := startPreview(t, bwry.String(), 120, 36, photo, tuitest.WithTrueColor())
	for _, view := range []string{"fit", "1:1 at"} {
		if view != "fit" {
			if err := term.SendKeys("z"); err != nil {
				t.Fatal(err)
			}
			if err := term.WaitForText(view, slow*20*time.Second); err != nil {
				t.Fatal(err)
			}
		}
		ready(t, term)
		s, bad, n := term.Screen(), 0, 0
		for row := 2; row < 33; row++ {
			for col := range 83 {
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
			t.Errorf("view %s: %d of %d cell colours are not panel inks", view, bad, n)
		}
	}
	quit(t, term)
}

func TestPreviewZoomOnTerminal(t *testing.T) {
	t.Parallel()
	term := startPreview(t, mono.String(), 120, 36, stripes(t, mono, "stripes.png"), tuitest.WithTrueColor())
	ready(t, term)
	for _, k := range []struct{ key, wait string }{{"z", "1:1 at 358,209"}, {"L", "1:1 at 378,209"}} {
		if err := term.SendKeys(k.key); err != nil {
			t.Fatal(err)
		}
		if err := term.WaitForStable(func(s tuitest.Screen) bool { return strings.Contains(s.Text(), k.wait) }, slow*20*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	term.AssertGoldenStyled(t, "preview-zoom-120x36")
	quit(t, term)
}

package main

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/protocol"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

func TestPreviewOldClearKeepsNewMessage(t *testing.T) {
	m := testPreview(t)
	drive(m, doneMsg{text: "Sent."})
	first := m.shown
	drive(m, doneMsg{text: "Volume set."})
	drive(m, clearMsg{first})
	if m.status != "Volume set." {
		t.Errorf("status %q, want %q: the timer of the first message cleared the second one", m.status, "Volume set.")
	}
	drive(m, clearMsg{m.shown})
	if m.status != "" {
		t.Errorf("status %q after its own timer, want none", m.status)
	}
}

// sendingPreview gives testPreview after s on a shell with the link l. The
// send itself does not run.
func sendingPreview(t *testing.T, l *link) *previewModel {
	t.Helper()
	m := testPreview(t)
	m.sh = &shell{l: l}
	m.Update(press("s"))
	if !m.sending {
		t.Fatalf("no send after s: %q", m.status)
	}
	return m
}

func statusRow(m *previewModel) string { return strings.Split(plain(m), "\n")[m.h-2] }

func TestPreviewSendShowsTheRefreshStage(t *testing.T) {
	m := sendingPreview(t, &link{conn: &ble.Conn{}})
	drive(m, progMsg{100, 100})
	if row := statusRow(m); !strings.Contains(row, "refreshing") || strings.Contains(row, "100%") {
		t.Errorf("status line with all data sent: %q, want the refresh stage and no 100%%", row)
	}
	if pb := m.View().ProgressBar; pb == nil || pb.State != tea.ProgressBarIndeterminate {
		t.Errorf("terminal progress bar %+v during the refresh, want indeterminate", pb)
	}
}

func TestPreviewSendPostsEachPercentOnce(t *testing.T) {
	sh, err := fakePreviewShell(t.Context(), panel{3, 800, 480}, "")
	if err != nil {
		t.Fatal(err)
	}
	m := onShell(t, sh)
	var posts []progMsg
	m.post = func(msg tea.Msg) { posts = append(posts, msg.(progMsg)) }
	if sent, ok := m.send()().(sentMsg); !ok || sent.err != nil {
		t.Fatalf("the send gave %+v", sent)
	}
	if last := posts[len(posts)-1]; len(posts) != 101 || last.n != last.total {
		t.Errorf("%d messages, the last one %+v; want one for each percent, and the end", len(posts), last)
	}
}

func TestPreviewSendShowsTheReconnect(t *testing.T) {
	m := sendingPreview(t, &link{conn: &ble.Conn{}, closing: true})
	if row := statusRow(m); !strings.Contains(row, "reconnecting") || strings.Contains(row, "0%") {
		t.Errorf("status line before a reconnect: %q, want the reconnect stage and no percent", row)
	}
	drive(m, progMsg{10, 100})
	if row := statusRow(m); !strings.Contains(row, "sending") || !strings.Contains(row, "10%") {
		t.Errorf("status line after the first data: %q, want sending 10%%", row)
	}
}

func TestPreviewSendErrorAfterTheData(t *testing.T) {
	const unknown = "Result not known: the display may show the new image."
	for _, c := range []struct {
		name    string
		whole   bool
		err     error
		unknown bool
	}{
		{"link lost after the data", true, opendisplay.ErrDisconnected, true},
		{"no END reply", true, fmt.Errorf("direct write END: %w", opendisplay.ErrTimeout), true},
		{"session lost after the data", true, opendisplay.ErrSessionLost, true},
		{"refresh refused", true, opendisplay.ErrRefreshFailed, false},
		{"link lost during the data", false, opendisplay.ErrDisconnected, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := sendingPreview(t, &link{conn: &ble.Conn{}})
			drive(m, sentMsg{whole: c.whole, err: c.err})
			if got := m.status == unknown; got != c.unknown || !m.bad {
				t.Errorf("status %q (stays until a key: %v); want the unknown result: %v", m.status, m.bad, c.unknown)
			}
		})
	}
}

func TestPreviewLinkDropAtEndLeavesTheResultOpen(t *testing.T) {
	fd, err := fakeDisplayWith(panel{0, 800, 480}.config())
	if err != nil {
		t.Fatal(err)
	}
	fd.drop = protocol.CmdDirectWriteEnd
	sh, err := shellOn(t.Context(), fd)
	if err != nil {
		t.Fatal(err)
	}
	m := onShell(t, sh)
	m.post = func(msg tea.Msg) { m.Update(msg) }
	drive(m, press("s"))
	if want := "Result not known: the display may show the new image."; m.sending || m.status != want {
		t.Fatalf("after a link drop at END: sending %v, status %q; want %q", m.sending, m.status, want)
	}
}

func TestPreviewSpinsDuringTheRefresh(t *testing.T) {
	m := sendingPreview(t, &link{conn: &ble.Conn{}})
	m.motion = true
	m.progress(100, 100)
	m.animate()
	first := m.spinner()
	time.Sleep(100 * time.Millisecond)
	m.animating = false
	if m.animate() == nil || m.spinner() == first {
		t.Fatalf("the spinner stays at %q during the refresh, want a new frame each 80 ms", first)
	}
}

func TestPreviewAtRestDrawsNoFrames(t *testing.T) {
	m := testPreview(t)
	m.motion = true
	for range 1000 {
		m.animating, m.lastFrame = false, time.Time{}
		if m.animate() == nil {
			return
		}
	}
	t.Error("the preview draws 60 frames a second with nothing that moves")
}

func TestPreviewStopNote(t *testing.T) {
	if note := testPreview(t).stopNote(nil); note != "" {
		t.Errorf("quit with no send: %q, want no line", note)
	}
	m := sendingPreview(t, &link{conn: &ble.Conn{}})
	const old, unknown = "The send was stopped. The display keeps its old image.\n", "Result not known: the display may show the new image.\n"
	lost := opendisplay.ErrDisconnected
	for _, c := range []struct {
		name string
		last tea.Msg
		want string
	}{
		{"before the send started", nil, old},
		{"with a send that does not end", heldMsg{}, unknown},
		{"during the data", sentMsg{err: lost}, old},
		{"with the last data frame out", sentMsg{whole: true, err: lost}, unknown},
		{"after the refresh", sentMsg{whole: true}, "The display shows the new image.\n"},
	} {
		if note := m.stopNote(c.last); note != c.want {
			t.Errorf("quit %s: %q, want %q", c.name, note, c.want)
		}
	}
}

func TestPreviewStopNoteOfAVolumeWrite(t *testing.T) {
	const open = "Volume not known: the write was stopped. To set it, run \"opendisplay volume -set 31\".\n"
	for _, c := range []struct {
		name  string
		hold  uint16
		quit  bool
		want  string
		write bool
	}{
		{"quit before the write", 0, true, open, false},
		{"quit during the write", protocol.CmdConfigWrite, false, open, false},
		{"quit after the write", 0, false, "Volume 31%.\n", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Step 1: Start a volume write on a display that holds one command.
			fd, err := fakeDisplayWith(mono.config())
			if err != nil {
				t.Fatal(err)
			}
			sh, err := shellOn(t.Context(), fd)
			if err != nil {
				t.Fatal(err)
			}
			m, quit := quitting(t)
			m.sh, fd.hold = sh, c.hold
			drive(m, press("v"))
			drive(m, press("right"))
			cmd := m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
			if c.quit {
				quit()
			}
			if c.hold != 0 {
				time.AfterFunc(50*time.Millisecond, quit)
			}
			cmd()
			// Step 2: The line after the quit states only what the program knows.
			if note := m.stopNote(m.job.result()); note != c.want {
				t.Errorf("the note is %q, want %q", note, c.want)
			}
			if got := len(fd.written) > 0; got != c.write {
				t.Errorf("the display has a new config: %v, want %v", got, c.write)
			}
			quit()
		})
	}
}

func TestPreviewStopNoteAtEachFrame(t *testing.T) {
	frames := (800*480/8 + protocol.ChunkSize - 1) / protocol.ChunkSize
	for _, c := range []struct {
		name  string
		at    int
		whole bool
	}{
		{"the first data frame", 1, false},
		{"the frame before the last one", frames - 1, false},
		{"the last data frame", frames, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Step 1: End the link in data frame number c.at, which the display takes.
			fd, err := fakeDisplayWith(mono.config())
			if err != nil {
				t.Fatal(err)
			}
			fd.dropData = c.at
			sh, err := shellOn(t.Context(), fd)
			if err != nil {
				t.Fatal(err)
			}
			m := onShell(t, sh)
			// Step 2: Quit before the screen gets one message of the send.
			m.send()()
			if len(fd.image) != min(c.at*protocol.ChunkSize, 48000) {
				t.Fatalf("the display has %d bytes", len(fd.image))
			}
			note := m.stopNote(m.job.result())
			if unknown := strings.HasPrefix(note, "Result not known"); unknown != c.whole {
				t.Errorf("the note is %q; the display can have the whole image: %v", note, c.whole)
			}
		})
	}
}

func TestPreviewHeaderShowsADroppedLink(t *testing.T) {
	m := testPreview(t)
	l := &link{conn: &ble.Conn{}}
	m.sh = &shell{l: l}
	head := func() string { return strings.Split(plain(m), "\n")[0] }
	const want = "link dropped: the next send connects again"
	if strings.Contains(head(), want) {
		t.Fatalf("header with an open link: %q", head())
	}
	l.closing = true
	if !strings.Contains(head(), want) {
		t.Errorf("header after the link closed with no send: %q, want %q", head(), want)
	}
	m.acting = true
	if strings.Contains(head(), want) {
		t.Errorf("header while an action uses the link: %q, want no link check", head())
	}
}

func TestPreviewPollsTheLinkEachSecond(t *testing.T) {
	m := newPreview(t.Context(), "photo.png", image.NewGray(image.Rect(0, 0, 4, 4)), false, false)
	var polls []time.Duration
	m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		if _, ok := msg.(pollMsg); ok {
			polls = append(polls, d)
		}
		return nil
	}
	drive(m, linkMsg{name: "OD000000", t: opendisplay.Target{Width: 800, Height: 480, PanelIC: -1}})
	drive(m, pollMsg{})
	if !slices.Equal(polls, []time.Duration{time.Second, time.Second}) {
		t.Fatalf("polls %v after the link and one poll, want one second each time", polls)
	}
}

const blueZNotReady = "scan: no display in range after 5 s; is Bluetooth on? (org.bluez.Error.NotReady: Resource Not Ready)"

// bluetoothErr gives a Bluetooth failure with the BlueZ text msg, as a connect gives it.
func bluetoothErr(msg string) error { return fmt.Errorf("%w: %w", errBluetooth, errors.New(msg)) }

// squash gives s with no white space, so that a wrapped text matches its one-line form.
func squash(s string) string { return strings.Join(strings.Fields(s), "") }

// checkHint fails when the screen of m does not show the whole action of err
// and the start of problem, or when a line is wider than the window.
func checkHint(t *testing.T, m *previewModel, problem string, err error) {
	t.Helper()
	action := hint(err)
	if action == "" {
		t.Fatalf("no hint for %v", err)
	}
	v := plain(m)
	for i, l := range strings.Split(v, "\n") {
		if n := ansi.StringWidth(l); n > m.w {
			t.Fatalf("%d columns: line %d is %d wide", m.w, i, n)
		}
	}
	if !strings.Contains(squash(v), squash("hint: "+action)) || !strings.Contains(v, problem) {
		t.Errorf("%d columns: no whole action %q or no problem %q on screen:\n%s", m.w, action, problem, v)
	}
}

func TestPreviewSendFailureShowsTheHint(t *testing.T) {
	for _, err := range []error{fmt.Errorf("direct write start: %w", opendisplay.ErrPanelBusy), opendisplay.ErrAuthRequired} {
		for _, w := range []int{64, 80, 120, 200} {
			m := sendingPreview(t, &link{conn: &ble.Conn{}})
			drive(m, tea.WindowSizeMsg{Width: w, Height: 14})
			drive(m, sentMsg{err: err})
			checkHint(t, m, "send failed", err)
		}
	}
}

func TestPreviewFailedConnectShowsTheHint(t *testing.T) {
	err := bluetoothErr(blueZNotReady)
	for _, w := range []int{64, 80, 120, 200} {
		m := newPreview(t.Context(), "photo.png", image.NewGray(image.Rect(0, 0, 4, 4)), false, false)
		m.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
		drive(m, tea.WindowSizeMsg{Width: w, Height: 14})
		drive(m, linkMsg{err: err})
		if head := strings.Split(plain(m), "\n")[0]; !strings.Contains(head, "not connected") || strings.Contains(head, "scan") {
			t.Errorf("%d columns: header %q, want only the short problem", w, head)
		}
		checkHint(t, m, "cannot use Bluetooth", err)
		drive(m, press("down"))
		checkHint(t, m, "cannot use Bluetooth", err)
	}
}

func footer(m *previewModel) string { return strings.Split(plain(m), "\n")[m.h-1] }

func TestPreviewFooterShowsBeepOnlyWithABuzzer(t *testing.T) {
	m := testPreview(t)
	if foot := footer(m); !strings.Contains(foot, "b beep") {
		t.Errorf("footer with a buzzer: %q, want b beep", foot)
	}
	for name, msg := range map[string]linkMsg{
		"no link":   {err: errors.New("no display in range")},
		"no buzzer": {sh: m.sh, t: m.t, name: m.name, volume: -1},
	} {
		quiet := newPreview(t.Context(), "photo.png", m.src, false, false)
		quiet.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
		drive(quiet, tea.WindowSizeMsg{Width: 120, Height: 36})
		drive(quiet, msg)
		if foot := footer(quiet); strings.Contains(foot, "beep") {
			t.Errorf("%s: footer %q, want no beep", name, foot)
		}
	}
}

func TestPreviewConnectsAgainAfterAFailedConnect(t *testing.T) {
	// Step 1: Fail the first connect with a changed setting.
	m := newPreview(t.Context(), "photo.png", image.NewGray(image.Rect(0, 0, 4, 4)), false, false)
	m.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
	calls := 0
	m.connect = func() tea.Msg { calls++; return linkMsg{err: errors.New("no display in range")} }
	drive(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	drive(m, press("right"))
	drive(m, linkMsg{err: errors.New("no display in range")})
	if foot := footer(m); !strings.Contains(foot, "s connect") || strings.Contains(foot, "s send") {
		t.Errorf("footer after a failed connect: %q, want s connect", foot)
	}
	// Step 2: Press s. The preview connects one time, and a second s waits.
	_, cmd := m.Update(press("s"))
	if head := strings.Split(plain(m), "\n")[0]; !strings.Contains(head, "connecting") {
		t.Errorf("header after s: %q, want connecting", head)
	}
	if row := statusRow(m); strings.Contains(row, "no display in range") {
		t.Errorf("status after s: %q, want no old error", row)
	}
	drive(m, press("s"))
	if calls != 0 {
		t.Errorf("a second s started %d connects, want none", calls)
	}
	drive(m, cmd())
	if calls != 1 {
		t.Errorf("%d connects after one s, want 1", calls)
	}
	// Step 3: The new failure shows, and the setting is still there.
	if row := statusRow(m); !strings.Contains(row, "no display in range") {
		t.Errorf("status after the second failure: %q, want the error", row)
	}
	if !m.ctrl("dither").changed() {
		t.Error("the setting went back to its default")
	}
}

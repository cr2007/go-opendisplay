package main

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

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
		n       int
		err     error
		unknown bool
	}{
		{"link lost after the data", 100, opendisplay.ErrDisconnected, true},
		{"no END reply", 100, fmt.Errorf("direct write END: %w", opendisplay.ErrTimeout), true},
		{"session lost after the data", 100, opendisplay.ErrSessionLost, true},
		{"refresh refused", 100, opendisplay.ErrRefreshFailed, false},
		{"link lost during the data", 50, opendisplay.ErrDisconnected, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := sendingPreview(t, &link{conn: &ble.Conn{}})
			drive(m, progMsg{c.n, 100})
			drive(m, sentMsg{err: c.err})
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
	m := testPreview(t)
	m.sh, m.post = sh, func(msg tea.Msg) { m.Update(msg) }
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

func TestPreviewStopNote(t *testing.T) {
	if note := testPreview(t).stopNote(); note != "" {
		t.Errorf("quit with no send: %q, want no line", note)
	}
	m := sendingPreview(t, &link{conn: &ble.Conn{}})
	drive(m, progMsg{50, 100})
	if note := m.stopNote(); note != "The send was stopped. The display keeps its old image.\n" {
		t.Errorf("quit during the data: %q, want the old image kept", note)
	}
	drive(m, progMsg{100, 100})
	if note := m.stopNote(); note != "Result not known: the display may show the new image.\n" {
		t.Errorf("quit during the refresh: %q, want the result not known", note)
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

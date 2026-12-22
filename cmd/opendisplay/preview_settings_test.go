package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestPreviewSettingsStayInSight(t *testing.T) {
	m := testPreview(t)
	for h := 14; h <= 40; h++ {
		drive(m, tea.WindowSizeMsg{Width: 64, Height: h})
		for _, c := range m.ctrls {
			if v := plain(m); !strings.Contains(v, c.name) {
				t.Fatalf("64x%d hides %s:\n%s", h, c.name, v)
			}
		}
	}
}

func TestPreviewTasks(t *testing.T) {
	for _, c := range []struct {
		task, keys string
		ok         func(m *previewModel) bool
	}{
		{"fill the panel", "f right", func(m *previewModel) bool { return m.ctrl("fit").value() == "cover" }},
		{"turn the image by 180 degrees", "r r r", func(m *previewModel) bool { return m.options().Rotate == 180 }},
		{"make the image brighter", "e right right right right", func(m *previewModel) bool { return m.ctrl("exposure").value() == "1.20" }},
		{"undo one change", "e right right x", func(m *previewModel) bool { return m.options().Dither.Exposure == 1 }},
		{"undo all changes", "e right f right r right X", func(m *previewModel) bool {
			return m.options() == newPreview(m.ctx, "", m.src, false, false).options()
		}},
		{"undo a volume change", "v right x", func(m *previewModel) bool { return m.ctrl("volume").v == 30 && !m.ctrl("volume").changed() }},
	} {
		m := testPreview(t)
		for k := range strings.FieldsSeq(c.keys) {
			drive(m, press(k))
		}
		if !c.ok(m) {
			t.Errorf("%s: %q does not do it:\n%s", c.task, c.keys, plain(m))
		}
	}
}

func TestPreviewShowsAFailedAction(t *testing.T) {
	m := testPreview(t)
	lost := errors.New("link lost")
	for _, msg := range []tea.Msg{sentMsg{err: lost}, doneMsg{err: lost}} {
		_, m.sending = msg.(sentMsg)
		m.acting = !m.sending
		drive(m, msg)
		if v := plain(m); !m.bad || !strings.Contains(v, "link lost  (any key)") {
			t.Fatalf("%T: the error is not on the screen:\n%s", msg, v)
		}
		drive(m, press("down"))
		if v := plain(m); m.bad || strings.Contains(v, "link lost") {
			t.Fatalf("%T: the error stays after a key:\n%s", msg, v)
		}
	}
	if m.sending || m.acting {
		t.Fatal("a failed action blocks the next one")
	}
}

func TestPreviewVolumeStaysPendingUntilWritten(t *testing.T) {
	sh, err := fakePreviewShell(t.Context(), panel{0, 800, 480}, "")
	if err != nil {
		t.Fatal(err)
	}
	m := testPreview(t)
	m.sh = sh
	vol := m.ctrl("volume")
	drive(m, press("v"))
	drive(m, press("right"))
	open := sh.open
	sh.open = func(context.Context) (*link, error) { return nil, errors.New("link lost") }
	drive(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !vol.pending() || !strings.Contains(plain(m), "link lost") {
		t.Fatalf("after a failed write: pending %v\n%s", vol.pending(), plain(m))
	}
	sh.open = open
	drive(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if vol.pending() || vol.def != 31 {
		t.Fatalf("after a good write: pending %v, default %.0f\n%s", vol.pending(), vol.def, plain(m))
	}
}

func TestPreviewMarksChangedSettings(t *testing.T) {
	m := testPreview(t)
	if v := plain(m); strings.Contains(v, "•") || strings.Contains(v, "reset") {
		t.Fatalf("a mark or a reset hint with no change:\n%s", v)
	}
	drive(m, press("e"))
	drive(m, press("right"))
	v := plain(m)
	noChangeMarks := !strings.Contains(v, "exposure•") || !strings.Contains(v, "x reset") || !strings.Contains(v, "┿")
	if noChangeMarks {
		t.Fatalf("want a dot at exposure, a notch at its default and the reset key:\n%s", v)
	}
	drive(m, press("x"))
	if v := plain(m); strings.Contains(v, "•") || strings.Contains(v, "┿") {
		t.Fatalf("a mark after the reset:\n%s", v)
	}
}

func TestPreviewExplainsEachValue(t *testing.T) {
	m := testPreview(t)
	drive(m, tea.WindowSizeMsg{Width: 64, Height: 14})
	for i, c := range m.ctrls {
		m.focus = i
		for range max(1, len(c.opts)) {
			text := c.help()
			badHelp := text == "" || !isASCII(text) || ansi.StringWidth(c.name+"  "+text) > 64
			if badHelp {
				t.Errorf("%s %s: help %q; want ASCII text that fits 64 columns with its name", c.name, c.value(), text)
			}
			if v := plain(m); !strings.Contains(v, text) {
				t.Errorf("%s %s: the screen does not show %q", c.name, c.value(), text)
			}
			c.change(1)
		}
	}
}

func TestPreviewSettingKeysAreFree(t *testing.T) {
	m := testPreview(t)
	used := map[string]string{}
	for _, b := range []key.Binding{keys.enter, keys.pick, keys.choose, keys.change, keys.pan, keys.reset, keys.resetAll,
		keys.send, keys.quit, keys.compare, keys.zoom, keys.beep} {
		for _, k := range b.Keys() {
			used[k] = b.Help().Desc
		}
	}
	for _, c := range m.ctrls {
		if other, taken := used[c.key]; taken || !strings.Contains(c.name, c.key) {
			t.Errorf("%s: key %q is in use for %q, or not in the name", c.name, c.key, other)
		}
		used[c.key] = fmt.Sprint("setting ", c.name)
	}
}

func TestPreviewLowWindowDropsBlankLinesThenGroupNames(t *testing.T) {
	m := testPreview(t)
	full := m.controlLines(true, true)
	groups, bare := m.controlLines(true, false), m.controlLines(false, false)
	for h, want := range map[int][]string{
		len(full): full, len(full) - 1: groups, len(groups) - 1: bare, len(bare) - 1: bare[:len(bare)-1],
	} {
		if got := m.controls(h); got != strings.Join(want, "\n") {
			t.Errorf("%d lines:\n%s\nwant:\n%s", h, got, strings.Join(want, "\n"))
		}
	}
}

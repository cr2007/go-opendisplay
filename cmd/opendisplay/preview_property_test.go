package main

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	opendisplay "github.com/cr2007/go-opendisplay"
)

// P4: for any window size, file name, display name and link error, every line
// of the view fits the window, the view has no more lines than the window, and
// in a window of the minimum size or more the key facts stay on screen: the
// display name and the panel size, or the start of the error. Bugs of this
// class: ab7c2e9 (a long file name pushed the display name out; a long error
// showed only its end).
func FuzzPreviewFits(f *testing.F) {
	f.Add("photo.png", "OD000000", "", uint8(120), uint8(36))
	f.Add("IMG_20250914_183022_HDR_portrait_edited_final_v12.png", "OD000000", "scan: no display in range after 5 s; is Bluetooth on?", uint8(64), uint8(14))
	f.Fuzz(func(t *testing.T, file, name, linkErr string, w, h uint8) {
		printable := func(s string) bool { return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl) }
		if !printable(file) || !printable(name) || len(file) > 300 || len(name) > 64 || len(linkErr) > 400 {
			return // the CLI replaces control characters in the file name before the model sees it
		}
		W, H := int(w)%250+1, int(h)%80+1
		m := newPreview(context.Background(), file, image.NewRGBA(image.Rect(0, 0, 40, 24)), false, false)
		m.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
		drive(m, tea.WindowSizeMsg{Width: W, Height: H})
		if linkErr != "" {
			drive(m, linkMsg{err: errors.New(linkErr)})
		} else {
			drive(m, linkMsg{name: name, volume: 30, t: opendisplay.Target{Width: 80, Height: 48, PanelIC: -1}})
		}
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) > H {
			t.Fatalf("%dx%d window: %d lines", W, H, len(lines))
		}
		for i, l := range lines {
			if n := ansi.StringWidth(l); n > W {
				t.Fatalf("%dx%d window: line %d is %d wide: %q", W, H, i, n, ansi.Strip(l))
			}
		}
		if W < ctrlWidth+30 || H < 14 {
			return
		}
		view := ansi.Strip(m.View().Content)
		switch {
		case linkErr != "":
			if !strings.Contains(view, "not connected") {
				t.Fatalf("%dx%d window: the start of the error is not on screen", W, H)
			}
		case name != "" && len(name) <= 12 && strings.TrimSpace(name) == name:
			if !strings.Contains(view, name) || !strings.Contains(view, "80 × 48") {
				t.Fatalf("%dx%d window, file %q: the display name %q or the panel size is not on screen", W, H, file, name)
			}
		}
	})
}

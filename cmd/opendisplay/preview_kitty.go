package main

// Kitty graphics: images placed by Unicode placeholders, and their life
// in the terminal (sent once per size, deleted by id).

import (
	"bytes"
	"fmt"
	"image"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

// useKitty: kitty cells carry the image id in a 256-colour code, so a
// terminal with fewer colours draws the image as text.
func (m *previewModel) useKitty() bool { return m.kitty && m.profile >= colorprofile.ANSI256 }

// frames are the frames on screen now.
func (m *previewModel) frames() []*frame { return append([]*frame{m.cur}, m.cmp...) }

// free deletes the kitty images of frames that go out of use. Only a delete
// by id reaches the virtual placements of Unicode placeholders.
func (m *previewModel) free(frames ...*frame) tea.Cmd {
	var s strings.Builder
	for _, f := range frames {
		if f != nil && f.id != 0 {
			s.WriteString(kittyDelete(f.id))
			f.id = 0
		}
	}
	if s.Len() == 0 {
		return nil
	}
	return tea.Raw(s.String())
}

// freeAll deletes every image that the run sent, after the program ends.
// The images are in the alt screen's own store, but Bubble Tea writes the
// output that waits at quit after it leaves the alt screen. So the deletes
// go in a short visit to the alt screen, which synchronized output hides.
func (m *previewModel) freeAll() string {
	var s strings.Builder
	for id, sent := range m.sentIDs {
		if sent {
			s.WriteString(kittyDelete(id))
		}
	}
	if s.Len() == 0 {
		return ""
	}
	return ansi.SetModeSynchronizedOutput + ansi.SetModeAltScreenSaveCursor + s.String() +
		ansi.ResetModeAltScreenSaveCursor + ansi.ResetModeSynchronizedOutput
}

// images sends the kitty images that the current layout needs.
func (m *previewModel) images() []tea.Cmd {
	if !m.useKitty() {
		return nil
	}
	var cmds []tea.Cmd
	for _, p := range m.placements() {
		if p.f.id != 0 && p.f.idLook == p.look(0) {
			continue
		}
		old := p.f.id
		m.nextID = m.nextID%254 + 1
		s, err := kittyTransmit(m.nextID, p.f.view.SubImage(p.crop), p.cols, p.rows)
		if err != nil {
			m.say(err.Error(), true)
			continue
		}
		p.f.id, p.f.idLook = m.nextID, p.look(0)
		m.sentIDs[m.nextID] = true
		if old != 0 {
			s += kittyDelete(old)
		}
		cmds = append(cmds, tea.Raw(s))
	}
	return cmds
}

// kittyCells is the text of a kitty image placed by Unicode placeholders.
// The id is the 256-colour foreground, which survives a 256-colour profile.
// Every cell carries both marks, so a clipped cell keeps its part.
func kittyCells(id, cols, rows int) []string {
	lines := make([]string, rows)
	var sb strings.Builder
	for r := range rows {
		sb.Reset()
		fmt.Fprintf(&sb, "\x1b[38;5;%dm", id)
		for c := range cols {
			sb.WriteRune(kitty.Placeholder)
			sb.WriteRune(kitty.Diacritic(r))
			sb.WriteRune(kitty.Diacritic(c))
		}
		sb.WriteString(ansi.ResetStyle)
		lines[r] = sb.String()
	}
	return lines
}

// kittyTransmit sends img as image id for a virtual placement of cols x rows.
func kittyTransmit(id int, img image.Image, cols, rows int) (string, error) {
	var b bytes.Buffer
	err := kitty.EncodeGraphics(&b, img, &kitty.Options{
		ID: id, Action: kitty.TransmitAndPut, Transmission: kitty.Direct, Format: kitty.PNG,
		VirtualPlacement: true, Columns: cols, Rows: rows, Quiet: 2, Chunk: true,
	})
	return b.String(), err
}

// kittyDelete frees image id and its data.
func kittyDelete(id int) string {
	return ansi.KittyGraphics(nil, "a=d", "d=I", fmt.Sprintf("i=%d", id), "q=2")
}

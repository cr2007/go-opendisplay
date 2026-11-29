package main

// The view of preview: the layout, the styles and the text rows.

import (
	"fmt"
	"image"
	"maps"
	"math"
	"slices"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

const ctrlWidth = 34

type placement struct {
	f          *frame
	cols, rows int
	x, y       int             // top left cell inside the image area
	crop       image.Rectangle // the part of the frame in the cells
}

// look is how a frame is drawn: its cells, the part of the frame they show,
// and the text mode (0 colour, 1 dark or 2 light background).
type look struct {
	cols, rows int
	crop       image.Rectangle
	text       int
}

func (p placement) look(text int) look { return look{p.cols, p.rows, p.crop, text} }

// area is the image area in cells: right of it the controls, above it the
// header and a blank row, below it a blank row, the status and the hints.
func (m *previewModel) area() (w, h int) { return m.w - ctrlWidth - 3, m.h - 5 }

// placements lays the frames out in the image area.
func (m *previewModel) placements() []placement {
	aw, ah := m.area()
	if aw < 10 || ah < 4 {
		return nil
	}
	if !m.compareGrid() {
		if m.cur == nil {
			return nil
		}
		b := m.cur.view.Bounds()
		c, r, crop := m.zoomCrop(b, aw, ah)
		if !m.zoom {
			c, r = fitCells(b.Dx(), b.Dy(), aw, ah, m.aspect)
			crop = b
		}
		return []placement{{m.cur, c, r, (aw - c) / 2, (ah - r) / 2, crop}}
	}
	cw, ch := (aw-2)/2, (ah-2)/2 // a gap column, and a label row under each
	var out []placement
	for i, f := range m.cmp {
		b := f.view.Bounds()
		c, r := fitCells(b.Dx(), b.Dy(), cw, ch, m.aspect)
		out = append(out, placement{f, c, r, (i%2)*(cw+2) + (cw-c)/2, (i/2)*(ch+1) + (ch - r), b})
	}
	return out
}

// compareGrid is true when the four compare frames are on screen.
func (m *previewModel) compareGrid() bool { return m.compare && len(m.cmp) == 4 }

// zoomed is true when the single frame shows its panel pixels 1:1.
func (m *previewModel) zoomed() bool { return m.zoom && !m.compareGrid() }

// zoomCrop is the 1:1 window of the zoom in frame bounds b: one panel pixel
// in each half cell of an aw x ah area, from the pan.
func (m *previewModel) zoomCrop(b image.Rectangle, aw, ah int) (cols, rows int, crop image.Rectangle) {
	cols, rows = min(aw, b.Dx()), min(ah, b.Dy()/2)
	at := b.Min.Add(m.pan)
	return cols, rows, image.Rectangle{at, at.Add(image.Pt(cols, 2*rows))}
}

// Styles: greys and weight only, like ink on paper. The one hue is the
// panel's own colour ink, when it has one.
var (
	faint = lipgloss.NewStyle().Faint(true)
	bold  = lipgloss.NewStyle().Bold(true)
)

// inkStyle is bold in the first colour ink of the panel, or bold only on a
// panel with black and white only.
func (m *previewModel) inkStyle() lipgloss.Style {
	if m.cur != nil {
		for _, c := range m.cur.idx.Palette {
			r, g, b, _ := c.RGBA()
			r, g, b = r>>8, g>>8, b>>8
			if max(r, g, b)-min(r, g, b) > 60 {
				return bold.Foreground(c)
			}
		}
	}
	return bold
}

func (m *previewModel) ink(s string) string { return m.inkStyle().Render(s) }

func (m *previewModel) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "opendisplay preview: " + m.file
	if m.sending {
		v.ProgressBar = tea.NewProgressBar(tea.ProgressBarDefault, int(m.sendFrac*100))
	}
	return v
}

// render lays the screen out as layers: the header, the image area with
// its frames, the controls on the right, the status and the hints.
func (m *previewModel) render() string {
	if m.w < ctrlWidth+30 || m.h < 14 {
		// One line, cut to the window: a wider line wraps and breaks the screen.
		return ansi.Truncate(fmt.Sprintf("Make the window larger: %d x %d at least.", ctrlWidth+30, 14), max(m.w, 0), "")
	}
	aw, ah := m.area()
	left, right := m.header()
	layers := []*lipgloss.Layer{
		lipgloss.NewLayer(left),
		lipgloss.NewLayer(right).X(m.w - lipgloss.Width(right)).Z(1),
		lipgloss.NewLayer(m.controls(ah)).X(aw + 3).Y(2),
		lipgloss.NewLayer(m.statusLine()).Y(m.h - 2),
		lipgloss.NewLayer(m.hints()).Y(m.h - 1),
	}
	places := m.placements()
	for i, p := range places {
		layers = append(layers, lipgloss.NewLayer(strings.Join(m.cells(p), "\n")).X(p.x).Y(2+p.y))
		if len(places) == 4 { // the compare grid; a single frame has no label row
			label := ansi.Truncate(fmt.Sprintf("%d %s", i+1, p.f.label), p.cols, "…")
			if p.f.label == m.ctrls[0].value() {
				label = m.ink(label)
			} else {
				label = faint.Render(label)
			}
			layers = append(layers, lipgloss.NewLayer(label).X(p.x).Y(2+p.y+p.rows))
		}
	}
	if m.cur == nil && m.linkErr == nil {
		layers = append(layers, lipgloss.NewLayer(faint.Render("waiting for the display")).X(max(0, aw/2-11)).Y(2+ah/2))
	}
	return lipgloss.NewCanvas(m.w, m.h).Compose(lipgloss.NewCompositor(layers...)).Render()
}

// cells is the text of placement p: kitty placeholders, half blocks in
// colour, or shade glyphs with no colour.
func (m *previewModel) cells(p placement) []string {
	if m.useKitty() {
		return kittyCells(p.f.id, p.cols, p.rows)
	}
	lk := p.look(m.textMode())
	if p.f.textLook != lk {
		px, err := cellPixels(p.f, m.t, p.crop, p.cols, p.rows)
		switch {
		case err != nil:
			p.f.text = []string{err.Error()}
		case lk.text == 0:
			p.f.text = halfBlocks(px)
		default:
			p.f.text = shades(px, m.light)
		}
		p.f.textLook = lk
	}
	return p.f.text
}

// textMode is 0 in colour, else 1 on a dark or 2 on a light background.
func (m *previewModel) textMode() int {
	switch {
	case m.profile > colorprofile.ASCII:
		return 0
	case m.light:
		return 2
	}
	return 1
}

func (m *previewModel) header() (left, right string) {
	switch {
	case m.linkErr != nil:
		right = m.ink("not connected: " + visible(strings.ReplaceAll(m.linkErr.Error(), "opendisplay: ", "")))
	case m.sh == nil && m.t.Width == 0:
		right = faint.Render("connecting " + m.spinner())
	case m.spinning():
		right = faint.Render("dithering " + m.spinner())
	}
	right = ansi.Truncate(right, m.w, "…") // the start of an error says what is wrong
	var rest string
	if m.name != "" {
		scheme := "mono"
		if m.cur != nil && len(m.cur.idx.Palette) > 2 {
			scheme = fmt.Sprintf("%d inks", len(m.cur.idx.Palette))
		}
		rest = faint.Render("  to  ") + bold.Render(m.name) + faint.Render(fmt.Sprintf("  %d × %d  %s", m.t.Width, m.t.Height, scheme))
		if m.zoomed() {
			rest += faint.Render(fmt.Sprintf("  1:1 at %d,%d", m.pan.X, m.pan.Y))
		}
	}
	// The display and the panel matter more than the file name, which the user typed.
	fw := max(12, m.w-lipgloss.Width(rest)-lipgloss.Width(right)-1)
	return faint.Render(middle(m.file, fw)) + rest, right
}

// middle cuts s to w cells in the middle: file names differ most at the end.
func middle(s string, w int) string {
	if ansi.StringWidth(s) <= w {
		return s
	}
	head := (w - 1) / 2
	return ansi.Truncate(s, head, "") + "…" + ansi.TruncateLeft(s, ansi.StringWidth(s)-(w-1-head), "")
}

func (m *previewModel) spinner() string {
	if !m.motion {
		return "..."
	}
	frames := spinner.MiniDot.Frames
	return frames[m.spin%len(frames)]
}

// bar draws frac of w cells as a heavy line on a light one.
func bar(frac float64, w int, fill lipgloss.Style) string {
	n := int(math.Round(min(max(frac, 0), 1) * float64(w)))
	return fill.Render(strings.Repeat("━", n)) + faint.Render(strings.Repeat("─", w-n))
}

// controls are the rows on the right, at most h of them.
func (m *previewModel) controls(h int) string {
	var out []string
	for i, c := range m.ctrls {
		if c.section != "" {
			if i > 0 {
				out = append(out, "")
			}
			out = append(out, faint.Render(c.section))
		}
		focus := i == m.focus
		mark, name := "  ", fmt.Sprintf("%-11s", c.name)
		if focus {
			mark, name = m.ink("› "), bold.Render(name)
		}
		var val string
		if c.opts != nil {
			v := c.value()
			if focus {
				v = "‹ " + v + " ›"
			}
			val = fmt.Sprintf("%*s", ctrlWidth-13, v)
		} else {
			fill := lipgloss.NewStyle()
			if focus {
				fill = m.inkStyle()
			}
			num := fmt.Sprintf("%7s", c.value())
			if c.pending {
				num = m.ink(num)
			}
			val = bar(c.bar.x, ctrlWidth-20, fill) + num
		}
		out = append(out, mark+name+val)
	}
	return strings.Join(out[:min(len(out), h)], "\n")
}

func (m *previewModel) statusLine() string {
	switch {
	case m.sending:
		w := min(30, m.w-20)
		return faint.Render("sending  ") + bar(m.sendBar.x, w, m.inkStyle()) + fmt.Sprintf("  %3.0f%%", m.sendBar.x*100)
	case m.bad:
		return m.ink(m.status) + faint.Render("  (any key)")
	case m.status == "" && m.ctrls[m.focus].pending:
		return faint.Render("Enter writes the volume. The display restarts.")
	}
	return m.status
}

// keys are the keys of the preview, in the order of the hints.
// panSteps are the pan keys, as steps of a quarter of the image area.
var panSteps = map[string]image.Point{
	"shift+left": {-1, 0}, "H": {-1, 0}, "shift+right": {1, 0}, "L": {1, 0},
	"shift+up": {0, -1}, "K": {0, -1}, "shift+down": {0, 1}, "J": {0, 1},
}

var keys = struct{ enter, pick, choose, change, pan, send, quit, compare, zoom, beep key.Binding }{
	enter:   key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "set volume")),
	pick:    key.NewBinding(key.WithKeys("1", "2", "3", "4"), key.WithHelp("1-4", "pick")),
	choose:  key.NewBinding(key.WithKeys("up", "k", "down", "j"), key.WithHelp("↑↓", "choose")),
	change:  key.NewBinding(key.WithKeys("left", "h", "right", "l"), key.WithHelp("←→", "change")),
	pan:     key.NewBinding(key.WithKeys(slices.Collect(maps.Keys(panSteps))...), key.WithHelp("⇧←→↑↓", "pan")),
	send:    key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "send")),
	quit:    key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),
	compare: key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "compare")),
	zoom:    key.NewBinding(key.WithKeys("z"), key.WithHelp("z", "1:1")),
	beep:    key.NewBinding(key.WithKeys("b"), key.WithHelp("b", "beep")),
}

// hints lists the keys that work now. A narrow window drops the last ones.
func (m *previewModel) hints() string {
	h := help.New()
	h.ShortSeparator = "   "
	h.Styles.ShortKey, h.Styles.ShortDesc, h.Styles.ShortSeparator, h.Styles.Ellipsis = lipgloss.NewStyle(), faint, lipgloss.NewStyle(), faint
	h.SetWidth(m.w)
	var b []key.Binding
	if m.ctrls[m.focus].pending {
		b = append(b, keys.enter)
	}
	if m.compare {
		b = append(b, keys.pick)
	}
	b = append(b, keys.choose, keys.change)
	zoom := keys.zoom
	if m.zoomed() {
		b = append(b, keys.pan)
		zoom.SetHelp("z", "fit")
	}
	return h.ShortHelpView(append(b, keys.send, keys.quit, keys.compare, zoom, keys.beep))
}

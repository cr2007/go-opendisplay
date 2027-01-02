package main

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
	x, y       int
	crop       image.Rectangle
}

type look struct {
	cols, rows int
	crop       image.Rectangle
	text       int
}

func (p placement) look(text int) look { return look{p.cols, p.rows, p.crop, text} }

func (m *previewModel) area() (w, h int) { return m.w - ctrlWidth - 3, m.h - 5 }

// placements gives the place of each image: one, or four in compare mode.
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
	cw, ch := (aw-2)/2, (ah-2)/2
	var out []placement
	for i, f := range m.cmp {
		b := f.view.Bounds()
		c, r := fitCells(b.Dx(), b.Dy(), cw, ch, m.aspect)
		out = append(out, placement{f, c, r, (i%2)*(cw+2) + (cw-c)/2, (i/2)*(ch+1) + (ch - r), b})
	}
	return out
}

func (m *previewModel) compareGrid() bool { return m.compare && len(m.cmp) == 4 }

func (m *previewModel) zoomed() bool { return m.zoom && !m.compareGrid() }

// zoomCrop gives the cells and the pixels of b that show at 1:1.
func (m *previewModel) zoomCrop(b image.Rectangle, aw, ah int) (cols, rows int, crop image.Rectangle) {
	cols, rows = min(aw, b.Dx()), min(ah, b.Dy()/2)
	at := b.Min.Add(m.pan)
	return cols, rows, image.Rectangle{at, at.Add(image.Pt(cols, 2*rows))}
}

var (
	faint = lipgloss.NewStyle().Faint(true)
	bold  = lipgloss.NewStyle().Bold(true)
)

// inkStyle gives the accent: the first strong colour of the panel, else bold.
func (m *previewModel) inkStyle() lipgloss.Style {
	if m.cur != nil {
		for _, c := range m.cur.idx.Palette {
			r, g, b, _ := c.RGBA()
			lo, hi := min(r, g, b), max(r, g, b)
			if uint8(255*float64(hi-lo)/float64(hi)) > 150 {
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
	switch {
	case m.waiting():
		v.ProgressBar = tea.NewProgressBar(tea.ProgressBarIndeterminate, 0)
	case m.sending:
		v.ProgressBar = tea.NewProgressBar(tea.ProgressBarDefault, int(m.sendFrac*100))
	}
	return v
}

// render gives the text of the screen. A window that is too small gets one line.
func (m *previewModel) render() string {
	if m.w < ctrlWidth+30 || m.h < 14 {
		return ansi.Truncate(fmt.Sprintf("Make the window larger: %d x %d at least.", ctrlWidth+30, 14), max(m.w, 0), "")
	}
	aw, ah := m.area()
	left, right := m.header()
	status := m.statusLine()
	layers := []*lipgloss.Layer{
		lipgloss.NewLayer(left),
		lipgloss.NewLayer(right).X(m.w - lipgloss.Width(right)).Z(1),
		lipgloss.NewLayer(m.controls(ah)).X(aw + 3).Y(2),
		lipgloss.NewLayer(status).Y(m.h - 1 - lipgloss.Height(status)).Z(1),
		lipgloss.NewLayer(m.hints()).Y(m.h - 1),
	}
	places := m.placements()
	for i, p := range places {
		layers = append(layers, lipgloss.NewLayer(strings.Join(m.cells(p), "\n")).X(p.x).Y(2+p.y))
		if len(places) == 4 {
			label := ansi.Truncate(fmt.Sprintf("%d %s", i+1, p.f.label), p.cols, "…")
			if p.f.label == m.ctrl("dither").value() {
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

// textMode gives 0 for colour blocks, 1 for shades on dark and 2 for shades on light.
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
		right = m.ink("not connected")
	case m.linkDropped():
		right = m.ink("link dropped: the next send connects again")
	case m.sh == nil && m.t.Width == 0:
		right = faint.Render("connecting " + m.spinner())
	case m.spinning():
		right = faint.Render("dithering " + m.spinner())
	}
	right = ansi.Truncate(right, m.w, "…")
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
	fw := max(12, m.w-lipgloss.Width(rest)-lipgloss.Width(right)-1)
	return faint.Render(middle(m.file, fw)) + rest, right
}

// linkDropped reports whether the next send connects again. It reads the link
// only when no send or action uses it.
func (m *previewModel) linkDropped() bool {
	freeLink := m.sh != nil && !m.sending && !m.acting
	return freeLink && m.sh.stale()
}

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
	return frames[m.spin%uint(len(frames))]
}

func bar(frac float64, w int, fill lipgloss.Style) string {
	n := int(math.Round(min(max(frac, 0), 1) * float64(w)))
	return fill.Render(strings.Repeat("━", n)) + faint.Render(strings.Repeat("─", w-n))
}

// slider gives the bar of c. A changed c has a notch at its default, but not
// in the first cell.
func slider(c *control, w int, fill lipgloss.Style) string {
	b := bar(c.bar.x, w, fill)
	at := int((c.def - c.lo) / (c.hi - c.lo) * float64(w))
	if !c.changed() || at == 0 {
		return b
	}
	notch := "┿"
	if float64(at) >= c.bar.x*float64(w) {
		notch = "┼"
	}
	return ansi.Cut(b, 0, at) + faint.Render(notch) + ansi.Cut(b, at+1, w)
}

func (c *control) label(style lipgloss.Style) string {
	head, tail, _ := strings.Cut(c.name, c.key)
	if c.changed() {
		tail += "•"
	}
	pad := strings.Repeat(" ", max(0, 11-ansi.StringWidth(head+c.key+tail)))
	return style.Render(head) + style.Underline(true).Render(c.key) + style.Render(tail+pad)
}

// controls gives the settings in h lines. A low window drops the blank lines
// first, then the group names.
func (m *previewModel) controls(h int) string {
	var out []string
	for drop := range 3 {
		if out = m.controlLines(drop < 2, drop < 1); len(out) <= h {
			break
		}
	}
	return strings.Join(out[:min(len(out), h)], "\n")
}

// controlLines gives one line for each setting. groups adds the group names,
// and blanks then adds a blank line between groups.
func (m *previewModel) controlLines(groups, blanks bool) []string {
	var out []string
	for i, c := range m.ctrls {
		if c.section != "" && groups {
			if i > 0 && blanks {
				out = append(out, "")
			}
			out = append(out, faint.Render(c.section))
		}
		out = append(out, m.controlLine(c, i == m.focus))
	}
	return out
}

// controlLine gives the mark, the name and the value of c. A number has a bar
// before its value.
func (m *previewModel) controlLine(c *control, focus bool) string {
	mark, name, fill, v := "  ", lipgloss.NewStyle(), lipgloss.NewStyle(), c.value()
	if focus {
		mark, name, fill = m.ink("› "), bold, m.inkStyle()
	}
	if c.opts != nil {
		if focus {
			v = "‹ " + v + " ›"
		}
		return mark + c.label(name) + fmt.Sprintf("%*s", ctrlWidth-13, v)
	}
	num := fmt.Sprintf("%7s", v)
	if c.pending() {
		num = m.ink(num)
	}
	return mark + c.label(name) + slider(c, ctrlWidth-20, fill) + num
}

func (m *previewModel) statusLine() string {
	switch {
	case m.sending:
		tail := fmt.Sprintf("%3.0f%%", m.sendBar.x*100)
		if m.waiting() {
			tail = m.spinner()
		}
		return faint.Render(fmt.Sprintf("%-14s", m.stage)) + bar(m.sendBar.x, min(30, m.w-20), m.inkStyle()) + "  " + tail
	case m.bad:
		return m.alert(m.status, m.action, "  (any key)")
	case m.status != "":
		return m.status
	case m.linkErr != nil:
		return m.alert(errText(m.linkErr), hint(m.linkErr), "")
	}
	c := m.ctrls[m.focus]
	return c.name + faint.Render("  "+c.help())
}

// alert gives problem in the ink, then the hint action and tail. When one line
// is too narrow, the problem gets its own line, cut at the end, and the action
// wraps below it, so that it stays whole.
func (m *previewModel) alert(problem, action, tail string) string {
	tail = faint.Render(tail)
	if action != "" {
		tail = "  hint: " + action + tail
	}
	if action == "" || lipgloss.Width(problem+tail) <= m.w {
		return m.ink(ansi.Truncate(problem, m.w-lipgloss.Width(tail), "…")) + tail
	}
	return lipgloss.NewStyle().Width(m.w).Render(m.ink(ansi.Truncate(problem, m.w, "…")) + "\n" + strings.TrimPrefix(tail, "  "))
}

var panSteps = map[string]image.Point{
	"shift+left": {-1, 0}, "H": {-1, 0}, "shift+right": {1, 0}, "L": {1, 0},
	"shift+up": {0, -1}, "K": {0, -1}, "shift+down": {0, 1}, "J": {0, 1},
}

var keys = struct {
	enter, pick, choose, change, pan, reset, resetAll, send, quit, compare, zoom, beep key.Binding
}{
	enter:    key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "set volume")),
	pick:     key.NewBinding(key.WithKeys("1", "2", "3", "4"), key.WithHelp("1-4", "pick")),
	choose:   key.NewBinding(key.WithKeys("up", "k", "down", "j"), key.WithHelp("↑↓", "choose")),
	change:   key.NewBinding(key.WithKeys("left", "h", "right", "l"), key.WithHelp("←→", "change")),
	pan:      key.NewBinding(key.WithKeys(slices.Collect(maps.Keys(panSteps))...), key.WithHelp("⇧←→↑↓", "pan")),
	reset:    key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "reset")),
	resetAll: key.NewBinding(key.WithKeys("X"), key.WithHelp("X", "reset all")),
	send:     key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "send")),
	quit:     key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),
	compare:  key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "compare")),
	zoom:     key.NewBinding(key.WithKeys("z"), key.WithHelp("z", "1:1")),
	beep:     key.NewBinding(key.WithKeys("b"), key.WithHelp("b", "beep")),
}

// hints gives the key help of the footer. It shows beep only when the display
// has a buzzer.
func (m *previewModel) hints() string {
	h := help.New()
	h.ShortSeparator = "   "
	h.Styles.ShortKey, h.Styles.ShortDesc, h.Styles.ShortSeparator, h.Styles.Ellipsis = lipgloss.NewStyle(), faint, lipgloss.NewStyle(), faint
	h.SetWidth(m.w)
	var b []key.Binding
	c := m.ctrls[m.focus]
	if c.pending() {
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
	send := keys.send
	if m.linkErr != nil {
		send.SetHelp("s", "connect")
	}
	b = append(b, send, keys.quit)
	if c.changed() {
		b = append(b, keys.reset)
	} else if slices.ContainsFunc(m.ctrls, (*control).changed) {
		b = append(b, keys.resetAll)
	}
	b = append(b, keys.compare, zoom)
	if m.hasBuzzer() {
		b = append(b, keys.beep)
	}
	return h.ShortHelpView(b)
}

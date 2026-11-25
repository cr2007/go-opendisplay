package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/payload"
)

var previewCmd = &command{
	name: "preview", args: "[flags] IMAGE", nargs: 1,
	summary: "Tune the dithered image in a terminal UI, then send it.",
	details: `preview connects, then shows the image as the panel will show it.
Change the dither mode, fit, rotation, exposure, saturation, tone, gamut
and palette; the image follows at once. "c" compares four dither modes.
"s" sends the frame. The first send is a full refresh; later sends change
only the pixels that differ (partial refresh) when the display allows it.
The buzzer volume is a control too: enter writes it and restarts the
display. Images use kitty graphics in Ghostty, kitty and WezTerm, and
text blocks in other terminals.`,
	examples: []string{"opendisplay preview photo.jpg", "opendisplay preview -image blocks photo.jpg"},
	exts:     uploadCmd.exts,
	flags:    previewFlags,
}

func init() { commands = append(commands, previewCmd) }

func previewFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	d := deviceFlags(fs)
	mode := fs.String("image", "auto", "draw images with `MODE`: auto, kitty or blocks")
	still := fs.Bool("no-motion", false, "show every change at once, with no animation")
	return func(ctx context.Context, args []string, _ opener) error {
		if !slices.Contains([]string{"auto", "kitty", "blocks"}, *mode) {
			return usagef("-image must be auto, kitty or blocks")
		}
		if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
			return usagef("preview needs a terminal; use upload in scripts")
		}
		if serving() {
			return usagef("serve runs: stop it before preview, which holds its own link")
		}
		src, err := decodeImage(args[0])
		if err != nil {
			return err
		}
		useKitty := *mode == "kitty" || *mode == "auto" && kittyTerminal()
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		m := newPreview(ctx, filepath.Base(args[0]), src, useKitty, !*still)
		m.connect = func() tea.Msg { return connectPreview(ctx, d) }
		// The status line and scan notes would draw over the UI.
		oldErr, oldTTY := stderr, st.tty
		stderr, st.tty = io.Discard, false
		defer func() { stderr, st.tty = oldErr, oldTTY }()
		p := tea.NewProgram(m, tea.WithContext(ctx))
		m.post = p.Send
		_, err = p.Run()
		if m.sh != nil && m.sh.l != nil {
			m.sh.l.dev.Close()
		}
		return err
	}
}

// kittyTerminal reports a terminal that draws kitty Unicode placeholders.
// tuios sets TERM_PROGRAM=ghostty in a pane when its host draws them.
func kittyTerminal() bool {
	p := os.Getenv("TERM_PROGRAM")
	return p == "ghostty" || p == "WezTerm" || os.Getenv("KITTY_WINDOW_ID") != ""
}

// previewShell opens the link of the preview; the terminal tests replace it.
var previewShell = connectShell

// connectPreview connects and reads what the preview needs from the config.
func connectPreview(ctx context.Context, d *devFlags) linkMsg {
	sh, err := previewShell(ctx, d)
	if err != nil {
		return linkMsg{err: err}
	}
	c := sh.l.cfg
	caps, err := c.Capabilities()
	if err != nil {
		sh.l.dev.Close()
		return linkMsg{err: err}
	}
	disp := c.Displays[0]
	m := linkMsg{sh: sh, t: opendisplay.TargetFor(caps), name: cmp.Or(sh.l.f.Name, sh.l.f.Address), volume: -1,
		uo: opendisplay.UploadOptions{Pipe: disp.SupportsPipeWrite(), StreamingDecompress: disp.SupportsStreamingDecompression(),
			Partial: imaging.PartialUpdateSupport(disp.PartialUpdateSupport), Scheme: imaging.ColorScheme(caps.ColorScheme)},
		zip: disp.SupportsZip() || disp.SupportsStreamingDecompression()}
	if len(c.Buzzers) > 0 {
		m.volume = duty(c.Buzzers[0])
	}
	return m
}

// Messages.
type (
	linkMsg struct {
		sh     *shell
		t      opendisplay.Target
		uo     opendisplay.UploadOptions
		zip    bool
		name   string
		volume int // -1: no buzzer
		err    error
	}
	ditherMsg struct {
		gen int
		f   *frame
		cmp []*frame
		err error
	}
	settleMsg struct{ gen int } // the controls were still for a moment
	progMsg   struct{ n, total int }
	sentMsg   struct {
		res opendisplay.UpdateResult
		d   time.Duration
		err error
	}
	doneMsg struct {
		text string
		err  error
	} // volume or beep
	frameMsg time.Time // an animation frame
	clearMsg struct{ at time.Time }
)

// frame is one dithered result.
type frame struct {
	opts  opendisplay.PrepareOptions
	data  []byte
	idx   *image.Paletted
	view  *image.RGBA // palette colours, in the orientation of the source
	label string

	id, cols, rows int      // kitty image and the cells it was sent for
	blocks         []string // half-block lines for cols x rows
}

// control is one row on the right.
type control struct {
	name, section string
	opts          []string // a choice; nil for a number
	i             int
	v, lo, hi     float64
	step          float64
	unit          string
	pending       bool // the value waits for enter
	bar           spring
}

func (c *control) value() string {
	if c.opts != nil {
		return c.opts[c.i]
	}
	if c.unit == "%" {
		return fmt.Sprintf("%.0f%%", c.v)
	}
	return fmt.Sprintf("%.2f", c.v)
}

func (c *control) frac() float64 { return (c.v - c.lo) / (c.hi - c.lo) }

// change moves the value one step; choices wrap, numbers stop at the ends.
func (c *control) change(dir int) bool {
	if c.opts != nil {
		c.i = (c.i + dir + len(c.opts)) % len(c.opts)
		return true
	}
	v := math.Round((c.v+float64(dir)*c.step)/c.step) * c.step
	v = min(max(v, c.lo), c.hi)
	if v == c.v {
		return false
	}
	c.v = v
	return true
}

type previewModel struct {
	ctx     context.Context
	file    string
	src     image.Image
	kitty   bool
	motion  bool
	connect tea.Cmd
	post    func(tea.Msg)
	after   func(time.Duration, tea.Msg) tea.Cmd // a timer; tests replace it

	sh      *shell
	t       opendisplay.Target
	uo      opendisplay.UploadOptions
	zip     bool
	name    string
	linkErr error

	ctrls   []*control
	focus   int
	gen     int
	cur     *frame
	compare bool
	cmp     []*frame
	busy    time.Time // a dither runs since then
	state   imaging.PartialState

	sending  bool
	sendBar  spring
	sendFrac float64
	acting   bool // a volume write or a beep runs
	status   string
	bad      bool

	w, h      int
	aspect    float64 // cell height over cell width
	nextID    int
	animating bool
	spin      int
	lastFrame time.Time
}

func newPreview(ctx context.Context, file string, src image.Image, kitty, motion bool) *previewModel {
	m := &previewModel{ctx: ctx, file: file, src: src, kitty: kitty, motion: motion, aspect: 2,
		after: func(d time.Duration, msg tea.Msg) tea.Cmd { return tea.Tick(d, func(time.Time) tea.Msg { return msg }) }}
	m.ctrls = []*control{
		{name: "dither", section: "image", opts: ditherModes()},
		{name: "fit", opts: []string{"contain", "cover", "stretch", "crop"}},
		{name: "rotate", opts: []string{"0°", "90°", "180°", "270°"}},
		{name: "exposure", v: 1, lo: 0.25, hi: 2, step: 0.05},
		{name: "saturation", v: 1, lo: 0, hi: 2, step: 0.05},
		{name: "tone", lo: 0, hi: 1, step: 0.05},
		{name: "gamut", lo: 0, hi: 1, step: 0.05},
		{name: "palette", opts: []string{"measured", "ideal"}},
	}
	for _, c := range m.ctrls {
		if c.opts == nil {
			c.bar.x = c.frac()
		}
	}
	return m
}

func (m *previewModel) Init() tea.Cmd {
	return tea.Batch(m.connect, tea.Raw("\x1b[16t")) // 16t asks for the cell size in pixels
}

// options are the prepare options of the controls.
func (m *previewModel) options() opendisplay.PrepareOptions {
	o := opendisplay.PrepareOptions{Dither: dither.DefaultOptions()}
	o.Dither.Mode, _ = dither.ParseMode(m.ctrls[0].value())
	o.Fit = fitModes[m.ctrls[1].value()]
	o.Rotate = m.ctrls[2].i * 90
	o.Dither.Exposure, o.Dither.Saturation = m.ctrls[3].v, m.ctrls[4].v
	o.Dither.Tone, o.Dither.Gamut = m.ctrls[5].v, m.ctrls[6].v
	o.Ideal = m.ctrls[7].i == 1
	return o
}

// redither starts a new dither once the controls are still for 90 ms.
func (m *previewModel) redither() tea.Cmd {
	if m.sh == nil && m.t.Width == 0 {
		return nil
	}
	m.gen++
	if m.busy.IsZero() {
		m.busy = time.Now()
	}
	return m.after(90*time.Millisecond, settleMsg{m.gen})
}

func (m *previewModel) ditherCmd() tea.Cmd {
	gen, t, src, o, compare := m.gen, m.t, m.src, m.options(), m.compare
	return func() tea.Msg {
		f, err := prepareFrame(src, t, o)
		if err != nil || !compare {
			return ditherMsg{gen: gen, f: f, err: err}
		}
		var cmp []*frame
		for _, mode := range compareModes(o.Dither.Mode.String()) {
			co := o
			co.Dither.Mode, _ = dither.ParseMode(mode)
			cf := f
			if mode != o.Dither.Mode.String() {
				if cf, err = prepareFrame(src, t, co); err != nil {
					return ditherMsg{gen: gen, err: err}
				}
			}
			cmp = append(cmp, cf)
		}
		return ditherMsg{gen: gen, f: f, cmp: cmp}
	}
}

func prepareFrame(src image.Image, t opendisplay.Target, o opendisplay.PrepareOptions) (*frame, error) {
	data, idx, err := opendisplay.Prepare(src, t, o)
	if err != nil {
		return nil, err
	}
	view, err := opendisplay.Preview(idx, t, o.Rotate)
	if err != nil {
		return nil, err
	}
	return &frame{opts: o, data: data, idx: idx, view: view, label: o.Dither.Mode.String()}, nil
}

// compareModes is the current mode and three others that look different.
func compareModes(cur string) []string {
	out := []string{cur}
	for _, m := range []string{"burkes", "floyd_steinberg", "atkinson", "ordered", "sierra"} {
		if len(out) < 4 && m != cur {
			out = append(out, m)
		}
	}
	return out
}

func (m *previewModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case uv.CellSizeEvent:
		if msg.Width > 0 && msg.Height > 0 {
			m.aspect = float64(msg.Height) / float64(msg.Width)
		}
	case linkMsg:
		if msg.err != nil {
			m.linkErr = msg.err
			break
		}
		m.sh, m.t, m.uo, m.zip, m.name, m.linkErr = msg.sh, msg.t, msg.uo, msg.zip, msg.name, nil
		if msg.volume >= 0 && !slices.ContainsFunc(m.ctrls, func(c *control) bool { return c.name == "volume" }) {
			m.ctrls = append(m.ctrls, &control{name: "volume", section: "display", v: float64(msg.volume), lo: 1, hi: maxDuty, step: 1, unit: "%"})
			m.ctrls[len(m.ctrls)-1].bar.x = m.ctrls[len(m.ctrls)-1].frac()
		}
		cmds = append(cmds, m.redither())
	case settleMsg:
		if msg.gen == m.gen {
			cmds = append(cmds, m.ditherCmd())
		}
	case ditherMsg:
		if msg.gen != m.gen {
			break // settings changed since
		}
		m.busy = time.Time{}
		if msg.err != nil {
			m.say(msg.err.Error(), true)
			break
		}
		m.cur, m.cmp = msg.f, msg.cmp
	case progMsg:
		m.sendFrac = float64(msg.n) / float64(max(msg.total, 1))
	case sentMsg:
		m.sending = false
		if msg.err != nil {
			m.say("send failed: "+msg.err.Error(), true)
			break
		}
		m.sendFrac = 1
		m.say(map[opendisplay.UpdateResult]string{
			opendisplay.UpdatedFull:    "Full refresh in " + secs(msg.d) + ".",
			opendisplay.UpdatedPartial: "Partial refresh in " + secs(msg.d) + ". No flash.",
			opendisplay.Unchanged:      "No pixel changed. Nothing sent.",
		}[msg.res], false)
		cmds = append(cmds, m.after(5*time.Second, clearMsg{time.Now()}))
	case doneMsg:
		m.acting = false
		if msg.err != nil {
			m.say(msg.err.Error(), true)
			break
		}
		m.say(msg.text, false)
		cmds = append(cmds, m.after(5*time.Second, clearMsg{time.Now()}))
	case clearMsg:
		if !m.bad {
			m.status = ""
		}
	case frameMsg:
		m.animating = false
	case tea.KeyPressMsg:
		cmds = append(cmds, m.key(msg))
	}
	cmds = append(cmds, m.images()...)
	if c := m.animate(); c != nil {
		cmds = append(cmds, c)
	}
	return m, tea.Batch(cmds...)
}

func (m *previewModel) say(text string, bad bool) { m.status, m.bad = text, bad }

func (m *previewModel) key(k tea.KeyPressMsg) tea.Cmd {
	if m.bad && k.String() != "q" && k.String() != "ctrl+c" {
		m.status, m.bad = "", false // a key dismisses an error
	}
	c := m.ctrls[m.focus]
	switch s := k.String(); s {
	case "q", "ctrl+c":
		if m.kitty {
			return tea.Sequence(tea.Raw(ansi.KittyGraphics(nil, "a=d", "d=A", "q=2")), tea.Quit)
		}
		return tea.Quit
	case "up", "k":
		m.focus = (m.focus - 1 + len(m.ctrls)) % len(m.ctrls)
	case "down", "j":
		m.focus = (m.focus + 1) % len(m.ctrls)
	case "left", "h", "right", "l":
		dir := 1
		if s == "left" || s == "h" {
			dir = -1
		}
		if !c.change(dir) {
			return nil
		}
		if c.name == "volume" {
			c.pending = true
			return nil
		}
		return m.redither()
	case "enter":
		if c.name == "volume" && c.pending {
			c.pending = false
			return m.withLink("Writing the volume", func(l *link) (string, error) {
				if err := setVolume(l, int(c.v)); err != nil {
					return "", err
				}
				m.sh.planned = true // the display restarts; connect again next time
				return fmt.Sprintf("Volume %.0f%%. The display restarts.", c.v), nil
			})
		}
	case "c":
		m.compare = !m.compare
		return m.redither()
	case "1", "2", "3", "4":
		if i := int(s[0] - '1'); m.compare && i < len(m.cmp) {
			m.ctrls[0].i = slices.Index(m.ctrls[0].opts, m.cmp[i].label)
			m.compare, m.focus = false, 0
			return m.redither()
		}
	case "b":
		return m.withLink("Beeping", func(l *link) (string, error) {
			// 2.7 kHz: the loudest note of the tested piezo.
			return "Beep.", l.dev.Buzzer(0, payload.BuzzerSingleTone(2700, 80, 1))
		})
	case "s":
		return m.send()
	}
	return nil
}

// withLink runs fn on the link in the background and reports its text.
func (m *previewModel) withLink(doing string, fn func(*link) (string, error)) tea.Cmd {
	if m.sh == nil || m.acting || m.sending {
		return nil
	}
	m.acting = true
	m.say(doing, false)
	sh, ctx := m.sh, m.ctx
	return func() tea.Msg {
		l, err := sh.open(ctx)
		if err != nil {
			return doneMsg{err: err}
		}
		defer sh.stop()
		text, err := fn(l)
		return doneMsg{text: text, err: err}
	}
}

func (m *previewModel) send() tea.Cmd {
	switch {
	case m.sh == nil:
		m.say("The display is not connected yet.", false)
		return nil
	case m.cur == nil || !m.busy.IsZero():
		m.say("Wait for the preview.", false)
		return nil
	case m.sending || m.acting:
		return nil
	}
	m.sending, m.sendFrac, m.sendBar = true, 0, spring{}
	m.say("", false)
	sh, ctx, f, uo, post, state := m.sh, m.ctx, m.cur, m.uo, m.post, &m.state
	fr := opendisplay.Frame{Data: f.data}
	if m.zip {
		fr.Compressed = imaging.Compress(f.data)
	}
	uo.Progress = func(n, total int) { post(progMsg{n, total}) }
	return func() tea.Msg {
		start := time.Now()
		l, err := sh.open(ctx)
		if err != nil {
			return sentMsg{err: err}
		}
		defer sh.stop()
		// state belongs to this goroutine until sentMsg: one send at a time.
		res, err := l.dev.Update(f.idx, fr, state, uo)
		return sentMsg{res: res, d: time.Since(start), err: err}
	}
}

// animate steps the springs and asks for the next frame while one moves.
func (m *previewModel) animate() tea.Cmd {
	now := time.Now()
	dt := min(now.Sub(m.lastFrame).Seconds(), 1.0/30) // a stall must not jump
	m.lastFrame = now
	moving := false
	for _, c := range m.ctrls {
		if c.opts == nil {
			if !m.motion {
				c.bar = spring{x: c.frac()}
			} else if c.bar.step(c.frac(), 30, dt) {
				moving = true
			}
		}
	}
	if !m.motion {
		m.sendBar = spring{x: m.sendFrac}
	} else if m.sendBar.step(m.sendFrac, 18, dt) {
		moving = true
	}
	if m.spinning() {
		m.spin = int(time.Since(m.busy) / (80 * time.Millisecond))
		moving = moving || m.motion
	}
	if !moving || m.animating {
		return nil
	}
	m.animating = true
	return m.after(time.Second/60, frameMsg(now))
}

// spinning is true once a dither or a link takes longer than 150 ms.
func (m *previewModel) spinning() bool {
	return !m.busy.IsZero() && time.Since(m.busy) > 150*time.Millisecond
}

// images sends the kitty images that the current layout needs.
func (m *previewModel) images() []tea.Cmd {
	if !m.kitty {
		return nil
	}
	var cmds []tea.Cmd
	for _, p := range m.placements() {
		if p.f.id != 0 && p.f.cols == p.cols && p.f.rows == p.rows {
			continue
		}
		old := p.f.id
		m.nextID = m.nextID%254 + 1
		s, err := kittyTransmit(m.nextID, p.f.view, p.cols, p.rows)
		if err != nil {
			m.say(err.Error(), true)
			continue
		}
		p.f.id, p.f.cols, p.f.rows = m.nextID, p.cols, p.rows
		if old != 0 {
			s += kittyDelete(old)
		}
		cmds = append(cmds, tea.Raw(s))
	}
	return cmds
}

const ctrlWidth = 34

type placement struct {
	f          *frame
	cols, rows int
	x, y       int // top left cell inside the image area
}

// area is the image area in cells: right of it the controls, above it the
// header and a blank row, below it a blank row, the status and the hints.
func (m *previewModel) area() (w, h int) { return m.w - ctrlWidth - 3, m.h - 5 }

// placements lays the frames out in the image area.
func (m *previewModel) placements() []placement {
	aw, ah := m.area()
	if aw < 10 || ah < 4 {
		return nil
	}
	if !m.compare || len(m.cmp) != 4 {
		if m.cur == nil {
			return nil
		}
		b := m.cur.view.Bounds()
		c, r := fitCells(b.Dx(), b.Dy(), aw, ah, m.aspect)
		return []placement{{m.cur, c, r, (aw - c) / 2, (ah - r) / 2}}
	}
	cw, ch := (aw-2)/2, (ah-2)/2 // a gap column, and a label row under each
	var out []placement
	for i, f := range m.cmp {
		b := f.view.Bounds()
		c, r := fitCells(b.Dx(), b.Dy(), cw, ch, m.aspect)
		out = append(out, placement{f, c, r, (i%2)*(cw+2) + (cw-c)/2, (i/2)*(ch+1) + (ch - r)})
	}
	return out
}

// Styles: greys and weight only, like ink on paper. The one hue is the
// panel's own colour ink, when it has one.
var (
	faint = ansi.NewStyle().Faint()
	bold  = ansi.NewStyle().Bold()
)

// ink styles s with the first colour ink of the panel, or bold on a panel
// with black and white only.
func (m *previewModel) ink(s string) string {
	if m.cur != nil {
		for _, c := range m.cur.idx.Palette {
			r, g, b, _ := c.RGBA()
			r, g, b = r>>8, g>>8, b>>8
			if max(r, g, b)-min(r, g, b) > 60 {
				return fmt.Sprintf("\x1b[1;38;2;%d;%d;%dm%s\x1b[m", r, g, b, s)
			}
		}
	}
	return bold.Styled(s)
}

func (m *previewModel) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "opendisplay preview: " + m.file
	if m.sending {
		v.ProgressBar = tea.NewProgressBar(tea.ProgressBarDefault, int(m.sendFrac*100))
	}
	return v
}

func (m *previewModel) render() string {
	if m.w < ctrlWidth+30 || m.h < 14 {
		return fmt.Sprintf("Make the window larger: %d x %d at least.", ctrlWidth+30, 14)
	}
	lines := make([]string, m.h)
	lines[0] = m.header()
	aw, ah := m.area()
	area := make([]string, ah)
	for i := range area {
		area[i] = strings.Repeat(" ", aw)
	}
	put := func(row, x int, s string, w int) { // a bad row is dropped, never a crash
		if row >= 0 && row < len(area) {
			area[row] = overlay(area[row], x, s, w)
		}
	}
	places := m.placements()
	for i, p := range places {
		cells := kittyCells(p.f.id, p.cols, p.rows)
		if !m.kitty {
			if len(p.f.blocks) != p.rows || p.f.cols != p.cols {
				p.f.blocks, p.f.cols, p.f.rows = halfBlocks(p.f.view, p.cols, p.rows), p.cols, p.rows
			}
			cells = p.f.blocks
		}
		for r, cl := range cells {
			put(p.y+r, p.x, cl, p.cols)
		}
		if len(places) == 4 { // the compare grid; a single frame has no label row
			label := fmt.Sprintf("%d %s", i+1, p.f.label)
			if p.f.label == m.ctrls[0].value() {
				label = m.ink(label)
			} else {
				label = faint.Styled(label)
			}
			put(p.y+p.rows, p.x, label, ansi.StringWidth(ansi.Strip(label)))
		}
	}
	if m.cur == nil && m.linkErr == nil {
		put(ah/2, max(0, aw/2-10), faint.Styled("waiting for the display"), 23)
	}
	panel := m.controls(ah)
	for i := range ah {
		lines[2+i] = area[i] + "   " + panel[i]
	}
	lines[m.h-2] = m.statusLine()
	lines[m.h-1] = m.hints()
	return strings.Join(lines, "\n")
}

// overlay writes s (w cells wide) into line at cell x. line is plain spaces
// left of x, so a byte cut there is a cell cut.
func overlay(line string, x int, s string, w int) string {
	left := ansi.Truncate(line, x, "")
	right := ansi.TruncateLeft(line, x+w, "")
	return left + strings.Repeat(" ", max(0, x-ansi.StringWidth(left))) + s + right
}

func (m *previewModel) header() string {
	left := faint.Styled(m.file)
	if m.name != "" {
		scheme := "mono"
		if m.cur != nil && len(m.cur.idx.Palette) > 2 {
			scheme = fmt.Sprintf("%d inks", len(m.cur.idx.Palette))
		}
		left += faint.Styled("  to  ") + bold.Styled(m.name) + faint.Styled(fmt.Sprintf("  %d × %d  %s", m.t.Width, m.t.Height, scheme))
	}
	right := ""
	switch {
	case m.linkErr != nil:
		right = m.ink("not connected: " + strings.ReplaceAll(m.linkErr.Error(), "opendisplay: ", ""))
	case m.sh == nil && m.t.Width == 0:
		right = faint.Styled("connecting " + m.spinner())
	case m.spinning():
		right = faint.Styled("dithering " + m.spinner())
	}
	return pad(left, m.w-ansi.StringWidth(ansi.Strip(right))) + right
}

func (m *previewModel) spinner() string {
	if !m.motion {
		return "..."
	}
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	return frames[m.spin%len(frames)]
}

// pad cuts or fills s to w cells.
func pad(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", w-ansi.StringWidth(ansi.Strip(s)))
}

// bar draws frac of w cells as a heavy line on a light one.
func bar(frac float64, w int, fill func(string) string) string {
	n := int(math.Round(min(max(frac, 0), 1) * float64(w)))
	return fill(strings.Repeat("━", n)) + faint.Styled(strings.Repeat("─", w-n))
}

func (m *previewModel) controls(h int) []string {
	out := make([]string, 0, h)
	for i, c := range m.ctrls {
		if c.section != "" {
			if i > 0 {
				out = append(out, "")
			}
			out = append(out, faint.Styled(c.section))
		}
		focus := i == m.focus
		mark, name := "  ", pad(c.name, 11)
		if focus {
			mark, name = m.ink("› "), bold.Styled(name)
		}
		var val string
		if c.opts != nil {
			v := c.value()
			if focus {
				v = "‹ " + v + " ›"
			}
			val = fmt.Sprintf("%*s", ctrlWidth-13, v)
		} else {
			fill := func(s string) string { return s }
			if focus {
				fill = m.ink
			}
			val = bar(c.bar.x, ctrlWidth-20, fill) + fmt.Sprintf("%7s", c.value())
			if c.pending {
				val = bar(c.bar.x, ctrlWidth-20, fill) + m.ink(fmt.Sprintf("%7s", c.value()))
			}
		}
		out = append(out, mark+name+val)
	}
	for len(out) < h {
		out = append(out, "")
	}
	return out[:h]
}

func (m *previewModel) statusLine() string {
	if m.sending {
		w := min(30, m.w-20)
		return faint.Styled("sending  ") + bar(m.sendBar.x, w, m.ink) + fmt.Sprintf("  %3.0f%%", m.sendBar.x*100)
	}
	if m.bad {
		return pad(m.ink(m.status)+faint.Styled("  (any key)"), m.w)
	}
	return pad(m.status, m.w)
}

func (m *previewModel) hints() string {
	type hint struct{ k, word string }
	hs := []hint{{"↑↓", "choose"}, {"←→", "change"}, {"c", "compare"}, {"s", "send"}, {"b", "beep"}, {"q", "quit"}}
	if m.compare {
		hs = append([]hint{{"1-4", "pick"}}, hs...)
	}
	if c := m.ctrls[m.focus]; c.pending {
		hs = append([]hint{{"enter", "set volume, restarts the display"}}, hs...)
	}
	var parts []string
	for _, h := range hs {
		parts = append(parts, h.k+" "+faint.Styled(h.word))
	}
	return pad(strings.Join(parts, "   "), m.w)
}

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
	"unicode"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"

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
"z" shows the panel pixels 1:1; shift with an arrow, or H J K L, pans.
"s" sends the frame. The first send is a full refresh; later sends change
only the pixels that differ (partial refresh) when the display allows it.
The buzzer volume is a control too: enter writes it and restarts the
display. Images use kitty graphics in Ghostty, kitty and WezTerm (with 256
colours or more), and text blocks in other terminals. A text block shows
only the inks of the panel, never a blend. With NO_COLOR set,
the image shows as shade glyphs.`,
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
		name := visible(filepath.Base(args[0]))
		m := newPreview(ctx, name, src, useKitty, !*still)
		m.connect = func() tea.Msg { return connectPreview(ctx, d) }
		// The status line and scan notes would draw over the UI.
		oldErr, oldTTY := stderr, st.tty
		stderr, st.tty = io.Discard, false
		defer func() { stderr, st.tty = oldErr, oldTTY }()
		p := tea.NewProgram(m, tea.WithContext(ctx))
		m.post = p.Send
		_, err = p.Run()
		fmt.Fprint(os.Stdout, m.freeAll())
		if m.sh != nil && m.sh.l != nil {
			m.sh.l.dev.Close()
		}
		if err == nil {
			err = m.linkErr // the shell gets the full text of a link that failed
		}
		return err
	}
}

// visible shows a control character as "?", as ls does: a file name or an
// error can hold a newline, a tab or a carriage return, which would break a row.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s)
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

	id       int // the kitty image, sent for idLook
	idLook   look
	text     []string // the image as text, drawn for textLook
	textLook look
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
	zoom    bool        // panel pixels 1:1
	pan     image.Point // the top left panel pixel of the zoom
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
	profile   colorprofile.Profile // the colours of the terminal
	light     bool                 // the terminal background is light
	aspect    float64              // cell height over cell width
	nextID    int
	sentIDs   [255]bool // the kitty ids that this run sent
	animating bool
	spin      int
	lastFrame time.Time
}

func newPreview(ctx context.Context, file string, src image.Image, kitty, motion bool) *previewModel {
	m := &previewModel{ctx: ctx, file: file, src: src, kitty: kitty, motion: motion, aspect: 2, profile: colorprofile.TrueColor,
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
	return tea.Batch(m.connect, tea.Raw("\x1b[16t"), tea.RequestBackgroundColor) // 16t asks for the cell size in pixels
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
	settle := m.after(90*time.Millisecond, settleMsg{m.gen})
	if !m.motion { // no frame ticks: one redraw shows the busy text of a slow dither
		return tea.Batch(settle, m.after(160*time.Millisecond, frameMsg(time.Now())))
	}
	return settle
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
		m.clampPan()
	case uv.CellSizeEvent:
		if msg.Width > 0 && msg.Height > 0 {
			m.aspect = float64(msg.Height) / float64(msg.Width)
		}
	case tea.ColorProfileMsg:
		m.profile = msg.Profile
	case tea.BackgroundColorMsg:
		m.light = !msg.IsDark()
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
		cmds = append(cmds, m.free(m.frames()...))
		m.cur, m.cmp = msg.f, msg.cmp
		m.clampPan()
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
	if m.bad && !key.Matches(k, keys.quit) {
		m.status, m.bad = "", false // a key dismisses an error
	}
	c := m.ctrls[m.focus]
	dir := 1
	if s := k.String(); s == "up" || s == "k" || s == "left" || s == "h" {
		dir = -1
	}
	switch {
	case key.Matches(k, keys.quit):
		return tea.Quit // previewFlags frees the kitty images after the program ends
	case key.Matches(k, keys.choose):
		m.focus = (m.focus + dir + len(m.ctrls)) % len(m.ctrls)
	case key.Matches(k, keys.change):
		if !c.change(dir) {
			return nil
		}
		if c.name == "volume" {
			c.pending = true
			return nil
		}
		return m.redither()
	case key.Matches(k, keys.enter):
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
	case key.Matches(k, keys.zoom):
		m.zoom = !m.zoom
		if m.zoom && m.cur != nil { // start in the middle of the frame
			aw, ah := m.area()
			m.pan = image.Pt(m.cur.view.Bounds().Dx()-aw, m.cur.view.Bounds().Dy()-2*ah).Div(2)
			m.clampPan()
		}
	case key.Matches(k, keys.pan):
		if m.zoomed() {
			aw, ah := m.area()
			step := panSteps[k.String()]
			m.pan = m.pan.Add(image.Pt(step.X*aw/4, step.Y*ah/2))
			m.clampPan()
		}
	case key.Matches(k, keys.compare):
		m.compare = !m.compare
		return m.redither()
	case key.Matches(k, keys.pick):
		if i := int(k.String()[0] - '1'); m.compare && i < len(m.cmp) {
			m.ctrls[0].i = slices.Index(m.ctrls[0].opts, m.cmp[i].label)
			m.compare, m.focus = false, 0
			return m.redither()
		}
	case key.Matches(k, keys.beep):
		return m.withLink("Beeping", func(l *link) (string, error) {
			// 2.7 kHz: the loudest note of the tested piezo.
			return "Beep.", l.dev.Buzzer(0, payload.BuzzerSingleTone(2700, 80, 1))
		})
	case key.Matches(k, keys.send):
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
		uo.Rebooted = l.rebooted
		res, err := l.dev.Update(f.idx, fr, state, uo)
		if err == nil {
			l.rebooted = false
		}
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

// clampPan keeps the zoom window inside the frame. It runs when the pan,
// the window or the frame changes.
func (m *previewModel) clampPan() {
	if m.cur == nil {
		return
	}
	b := m.cur.view.Bounds()
	aw, ah := m.area()
	m.pan.X = min(max(m.pan.X, 0), b.Dx()-min(aw, b.Dx()))
	m.pan.Y = min(max(m.pan.Y, 0), b.Dy()-2*min(ah, b.Dy()/2))
}

// spinning is true once a dither or a link takes longer than 150 ms.
func (m *previewModel) spinning() bool {
	return !m.busy.IsZero() && time.Since(m.busy) > 150*time.Millisecond
}

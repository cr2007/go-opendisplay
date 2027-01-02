package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/termtext"
	"github.com/cr2007/go-opendisplay/payload"
	"github.com/cr2007/go-opendisplay/protocol"
)

var previewCmd = &command{
	name: "preview", args: "[flags] IMAGE", nargs: 1,
	summary: "Tune the dithered image in a terminal UI, then send it.",
	details: `preview connects, then shows the image as the panel will show it.
Each setting has an underlined letter that goes to it, and a line that
explains its value; the image follows each change at once. A dot marks a
changed setting: "x" resets it, "X" resets all. "c" compares four dither modes.
"z" shows the panel pixels 1:1; shift with an arrow, or H J K L, pans.
"s" sends the frame. The first send is a full refresh; later sends change
only the pixels that differ (partial refresh) when the display allows it.
The buzzer volume is a control too: enter writes it to the display.
Images use kitty graphics in Ghostty, kitty and WezTerm (with 256
colours or more), and text blocks in other terminals. A text block shows
only the inks of the panel, never a blend. With NO_COLOR set,
the image shows as shade glyphs.`,
	examples: []string{"opendisplay preview photo.jpg", "opendisplay preview -image blocks photo.jpg"},
	exts:     uploadCmd.exts,
	flags:    previewFlags,
}

func init() { commands = append(commands, previewCmd) }

// checkPreviewStart gives a usage error when preview cannot start.
func checkPreviewStart(mode, file string) error {
	switch {
	case !slices.Contains([]string{"auto", "kitty", "blocks"}, mode):
		return usagef("-image must be auto, kitty or blocks")
	case file == "-":
		return usagef("preview cannot read the image from stdin; pass a file")
	case !isTerminal(os.Stdin) || !isTerminal(os.Stdout):
		return usagef("preview needs a terminal; use upload in scripts")
	case serving():
		return usagef("serve runs: stop it before preview, which holds its own link")
	}
	return nil
}

// previewFlags gives the body of preview. It runs the terminal UI, connects
// meanwhile, and closes each link at the end.
func previewFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	d := deviceFlags(fs)
	mode := fs.String("image", "auto", "draw images with `MODE`: auto, kitty or blocks")
	still := fs.Bool("no-motion", false, "show every change at once, with no animation")
	return func(ctx context.Context, args []string, _ opener) error {
		// Step 1: check and load the image
		if err := checkPreviewStart(*mode, args[0]); err != nil {
			return err
		}
		src, _, err := decodeImage(ctx, args[0])
		if err != nil {
			return err
		}
		// Step 2: set up the model and connect
		useKitty := *mode == "kitty" || *mode == "auto" && kittyTerminal()
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		name := termtext.Clean(filepath.Base(args[0]))
		m := newPreview(ctx, name, src, useKitty, !*still)
		m.connect = func() tea.Msg { return connectPreview(ctx, d) }
		// Step 3: run the UI with no stderr output
		oldErr, oldTTY := stderr, st.tty
		stderr, st.tty = io.Discard, false
		defer func() { stderr, st.tty = oldErr, oldTTY }()
		p := tea.NewProgram(m, tea.WithContext(ctx))
		m.post = p.Send
		ownCtrlC.Store(true)
		_, err = p.Run()
		ownCtrlC.Store(false)
		// Step 4: free images, close the link under a status line, then say how a stopped send ended
		fmt.Fprint(os.Stdout, m.freeAll())
		cancel()
		const closing = "closing the link to the display"
		if oldTTY {
			fmt.Fprint(oldErr, statusLine(closing, 0))
		}
		last := m.closeLink()
		if oldTTY {
			fmt.Fprint(oldErr, statusLine("", len(closing)))
		}
		fmt.Fprint(oldErr, m.stopNote(last))
		if err == nil {
			err = m.linkErr
		}
		return err
	}
}

type job struct {
	busy chan struct{}
	msg  tea.Msg
}

func newJob() *job { return &job{busy: make(chan struct{}, 1)} }

const jobWait = 10 * time.Second

type heldMsg struct{}

// result waits for the end of j, one use of the link, and gives its message. It gives
// nil for a job that did not start, and heldMsg for one that goes on after jobWait.
func (j *job) result() tea.Msg {
	select {
	case j.busy <- struct{}{}:
		defer func() { <-j.busy }()
		return j.msg
	case <-time.After(jobWait):
		return heldMsg{}
	}
}

// onLink gives the command that runs fn as the job of the link. Each use of
// the link goes through it, one at a time. After the end of m.ctx, fn does not start.
func (m *previewModel) onLink(fn func() tea.Msg) tea.Cmd {
	j, ctx := newJob(), m.ctx
	m.job = j
	return func() tea.Msg {
		j.busy <- struct{}{}
		defer func() { <-j.busy }()
		if ctx.Err() == nil {
			j.msg = fn()
		}
		return j.msg
	}
}

// closeLink waits for the last job and gives its message. It closes the link, also one that
// the job opened after the quit. Call it after the end of m.ctx.
func (m *previewModel) closeLink() tea.Msg {
	last := m.job.result()
	if last == (heldMsg{}) {
		return last
	}
	if late, ok := last.(linkMsg); ok && late.sh != nil {
		m.sh = late.sh
	}
	if m.sh != nil && m.sh.l != nil {
		m.sh.l.dev.Close()
	}
	return last
}

func kittyTerminal() bool {
	p := os.Getenv("TERM_PROGRAM")
	return p == "ghostty" || p == "WezTerm" || os.Getenv("KITTY_WINDOW_ID") != ""
}

var previewShell = connectShell

// connectPreview opens the link of preview and reads its values. The error is in linkMsg.err.
func connectPreview(ctx context.Context, d *devFlags) linkMsg {
	sh, err := previewShell(ctx, d)
	if err != nil {
		return linkMsg{err: err}
	}
	m := linkValues(sh.l)
	if m.err != nil {
		sh.l.dev.Close()
		return m
	}
	m.sh = sh
	return m
}

// linkValues gives the values that preview uses from the config of l, with no shell. The error is in
// linkMsg.err. The volume is -1 with no buzzer.
func linkValues(l *link) linkMsg {
	c, err := l.config()
	if err != nil {
		return linkMsg{err: err}
	}
	caps, err := c.Capabilities()
	if err != nil {
		return linkMsg{err: err}
	}
	disp := c.Displays[0]
	m := linkMsg{t: opendisplay.TargetFor(caps), name: cmp.Or(l.f.Name, l.f.Address), volume: -1,
		uo: opendisplay.UploadOptionsFor(disp), zip: disp.SupportsZlib()}
	m.uo.FullAfter = defaultFullAfter
	if len(c.Buzzers) > 0 {
		m.volume = duty(c.Buzzers[0])
	}
	return m
}

type (
	linkMsg struct {
		sh     *shell
		t      opendisplay.Target
		uo     opendisplay.UploadOptions
		zip    bool
		name   string
		volume int
		err    error
	}
	ditherMsg struct {
		gen int
		f   *frame
		cmp []*frame
		err error
	}
	settleMsg struct{ gen int }
	progMsg   struct{ n, total int }
	sentMsg   struct {
		now   *linkMsg
		res   opendisplay.UpdateResult
		d     time.Duration
		whole bool
		err   error
	}
	doneMsg struct {
		now  *linkMsg
		text string
		err  error
		ok   func()
	}
	frameMsg time.Time
	clearMsg struct{ shown int }
	pollMsg  struct{}
)

type frame struct {
	opts  opendisplay.PrepareOptions
	data  []byte
	idx   *image.Paletted
	view  *image.RGBA
	label string

	id       int
	idLook   look
	text     []string
	textLook look
}

type control struct {
	name, key, section string
	opts               []string
	i                  int
	v, def, lo, hi     float64
	step               float64
	unit               string
	bar                spring
}

// value gives the text of the current setting: the option, a percent or a number.
func (c *control) value() string {
	if c.opts != nil {
		return c.opts[c.i]
	}
	if c.unit == "%" {
		return fmt.Sprintf("%.0f%%", c.v)
	}
	return fmt.Sprintf("%.2f", c.v)
}

// frac gives the place of c between its limits: 0 to 1, or more for a display
// volume above MaxBuzzerVolume.
func (c *control) frac() float64 { return (c.v - c.lo) / (c.hi - c.lo) }

// changed reports whether c differs from its default, which is the value on
// the display for the volume.
func (c *control) changed() bool { return c.i != 0 || c.v != c.def }

// pending reports whether c is a volume that the display does not have yet.
func (c *control) pending() bool { return c.name == "volume" && c.changed() }

// reset sets the default value and reports whether the value changed.
func (c *control) reset() bool {
	was := c.changed()
	c.i, c.v = 0, c.def
	return was
}

// help explains the value of c, or c itself.
func (c *control) help() string {
	return cmp.Or(settingHelp[c.name+" "+c.value()], settingHelp[c.name])
}

var settingHelp = map[string]string{
	"dither burkes":              "Soft shades, little grain. The default.",
	"dither none":                "No dots: each pixel takes the nearest ink.",
	"dither ordered":             "A regular dot pattern, calm in flat areas.",
	"dither floyd_steinberg":     "Fine grain that keeps small detail.",
	"dither atkinson":            "More contrast: open whites, deep blacks.",
	"dither stucki":              "Sharp edges and smooth shades.",
	"dither sierra":              "Smooth shades, close to stucki.",
	"dither sierra_lite":         "Like floyd_steinberg, a little coarser.",
	"dither jarvis_judice_ninke": "The widest blend, very smooth.",
	"dither dizzy":               "Random order: no lines, more noise.",
	"palette measured":           "The inks as they look on a real panel.",
	"palette ideal":              "Pure ink colours, as in the image file.",
	"fit contain":                "The whole image, with white edges.",
	"fit cover":                  "Fills the panel and cuts the edges.",
	"fit stretch":                "Fills the panel and changes the shape.",
	"fit crop":                   "No scaling: the middle of the image.",
	"rotate":                     "Turns the image clockwise.",
	"exposure":                   "Above 1 is brighter, below 1 is darker.",
	"saturation":                 "Above 1 is more colour, 0 is grey.",
	"tone":                       "Lifts blacks to the darkest ink.",
	"gamut":                      "Moves colours towards the inks of the panel.",
	"volume":                     "Enter writes it to the display.",
}

// change moves c one step in the direction dir; a list goes round. It
// reports whether the value changed.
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
	after   func(time.Duration, tea.Msg) tea.Cmd

	sh      *shell
	job     *job
	t       opendisplay.Target
	name    string
	linkErr error

	ctrls   []*control
	focus   int
	gen     int
	cur     *frame
	compare bool
	zoom    bool
	pan     image.Point
	cmp     []*frame
	busy    time.Time
	state   imaging.PartialState

	sending  bool
	stage    string
	sendBar  spring
	sendFrac float64
	acting   bool
	stopped  string
	status   string
	bad      bool
	action   string
	shown    int

	w, h      int
	profile   colorprofile.Profile
	light     bool
	aspect    float64
	nextID    int
	sentIDs   [255]bool
	animating bool
	spin      uint
	lastFrame time.Time
}

// newPreview gives the model of preview with each setting at its default.
func newPreview(ctx context.Context, file string, src image.Image, kitty, motion bool) *previewModel {
	m := &previewModel{ctx: ctx, job: newJob(), file: file, src: src, kitty: kitty, motion: motion, aspect: 2, profile: colorprofile.TrueColor,
		after: func(d time.Duration, msg tea.Msg) tea.Cmd { return tea.Tick(d, func(time.Time) tea.Msg { return msg }) }}
	m.ctrls = []*control{
		{name: "dither", key: "d", section: "● ink", opts: ditherModes()},
		{name: "palette", key: "p", opts: []string{"measured", "ideal"}},
		{name: "fit", key: "f", section: "▢ place", opts: []string{"contain", "cover", "stretch", "crop"}},
		{name: "rotate", key: "r", opts: []string{"0°", "90°", "180°", "270°"}},
		{name: "exposure", key: "e", section: "◐ light", v: 1, def: 1, lo: 0.25, hi: 2, step: 0.05},
		{name: "saturation", key: "a", v: 1, def: 1, lo: 0, hi: 2, step: 0.05},
		{name: "tone", key: "t", lo: 0, hi: 1, step: 0.05},
		{name: "gamut", key: "g", lo: 0, hi: 1, step: 0.05},
	}
	for _, c := range m.ctrls {
		if c.opts == nil {
			c.bar.x = c.frac()
		}
	}
	return m
}

// Init starts the connect and asks the terminal for its cell size and background colour.
func (m *previewModel) Init() tea.Cmd {
	return tea.Batch(m.onLink(m.connect), tea.Raw("\x1b[16t"), tea.RequestBackgroundColor)
}

// ctrl gives the control with this name. It panics when there is none.
func (m *previewModel) ctrl(name string) *control {
	return m.ctrls[slices.IndexFunc(m.ctrls, func(c *control) bool { return c.name == name })]
}

// hasBuzzer reports whether the display is known and has a buzzer.
func (m *previewModel) hasBuzzer() bool {
	return slices.ContainsFunc(m.ctrls, func(c *control) bool { return c.name == "volume" })
}

func (m *previewModel) options() opendisplay.PrepareOptions {
	o := opendisplay.PrepareOptions{Dither: dither.DefaultOptions()}
	o.Dither.Mode, _ = dither.ParseMode(m.ctrl("dither").value())
	o.Fit = fitModes[m.ctrl("fit").value()]
	o.Rotate = m.ctrl("rotate").i * 90
	o.Dither.Exposure, o.Dither.Saturation = m.ctrl("exposure").v, m.ctrl("saturation").v
	o.Dither.Tone, o.Dither.Gamut = m.ctrl("tone").v, m.ctrl("gamut").v
	o.Ideal = m.ctrl("palette").i == 1
	return o
}

// redither starts a new frame generation that dithers when the controls stay
// still for 90 ms. It does nothing before the panel is known.
func (m *previewModel) redither() tea.Cmd {
	if m.sh == nil && m.t.Width == 0 {
		return nil
	}
	m.gen++
	if m.busy.IsZero() {
		m.busy = time.Now()
	}
	settle := m.after(90*time.Millisecond, settleMsg{m.gen})
	if !m.motion {
		return tea.Batch(settle, m.after(160*time.Millisecond, frameMsg(time.Now())))
	}
	return settle
}

// ditherCmd gives a command that prepares the frame of the controls, and in
// compare mode also the frames of three other dither modes.
func (m *previewModel) ditherCmd() tea.Cmd {
	gen, t, src, o, compare := m.gen, m.t, m.src, m.options(), m.compare
	return func() tea.Msg {
		f, err := prepareFrame(src, t, o)
		if err != nil || !compare {
			return ditherMsg{gen: gen, f: f, err: err}
		}
		modes := compareModes(o.Dither.Mode.String())
		cmp := make([]*frame, len(modes))
		cmp[0] = f
		var wg sync.WaitGroup
		for i, mode := range modes[1:] {
			wg.Go(func() {
				co := o
				co.Dither.Mode, err = dither.ParseMode(mode)
				cmp[i+1], err = prepareFrame(src, t, co)
			})
		}
		wg.Wait()
		return ditherMsg{gen: gen, f: f, cmp: cmp, err: err}
	}
}

// prepareFrame runs [opendisplay.Prepare] and [opendisplay.Preview] and gives both results as a frame.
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

// compareModes gives cur and up to three other dither modes to compare with it.
func compareModes(cur string) []string {
	out := []string{cur}
	for _, m := range []string{"burkes", "floyd_steinberg", "atkinson", "ordered", "sierra"} {
		if len(out) < 4 && m != cur {
			out = append(out, m)
		}
	}
	return out
}

// Update applies msg to the model, then returns the commands for the images,
// the animation and the work that msg started.
func (m *previewModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Step 1: Apply the message.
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
		m.status = ""
		if msg.err != nil {
			m.linkErr = msg.err
			break
		}
		m.sh, m.linkErr = msg.sh, nil
		cmds = append(cmds, m.adopt(&msg), m.poll())
	case pollMsg:
		cmds = append(cmds, m.poll())
	case settleMsg:
		if msg.gen == m.gen {
			cmds = append(cmds, m.ditherCmd())
		}
	case ditherMsg:
		if msg.gen != m.gen {
			break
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
		m.progress(msg.n, msg.total)
	case sentMsg:
		m.sending = false
		cmds = append(cmds, m.adopt(msg.now))
		if msg.err != nil {
			m.warn(msg.failText())
			break
		}
		m.sendFrac = 1
		cmds = append(cmds, m.done(map[opendisplay.UpdateResult]string{
			opendisplay.UpdatedFull:    "Full refresh in " + secs(msg.d) + ".",
			opendisplay.UpdatedPartial: "Partial refresh in " + secs(msg.d) + ". No flash.",
			opendisplay.Unchanged:      "No pixel changed since the last upload. Nothing sent.",
		}[msg.res], nil))
	case doneMsg:
		m.acting = false
		cmds = append(cmds, m.adopt(msg.now))
		if msg.err != nil {
			m.warn(errText(msg.err), hint(msg.err))
			break
		}
		cmds = append(cmds, m.done(msg.text, msg.ok))
	case clearMsg:
		if msg.shown == m.shown {
			m.status = ""
		}
	case frameMsg:
		m.animating = false
	case tea.KeyPressMsg:
		cmds = append(cmds, m.key(msg))
	}
	// Step 2: Update the images and the animation.
	cmds = append(cmds, m.images()...)
	if c := m.animate(); c != nil {
		cmds = append(cmds, c)
	}
	return m, tea.Batch(cmds...)
}

// adopt takes the values of the link that a job used, or nothing for nil. It
// gives the command for a new preview when the panel changed.
func (m *previewModel) adopt(now *linkMsg) tea.Cmd {
	if now == nil {
		return nil
	}
	m.name = now.name
	m.adoptVolume(float64(now.volume))
	samePanel := m.cur != nil && reflect.DeepEqual(m.t, now.t)
	if samePanel {
		return nil
	}
	m.t = now.t
	m.state.Invalidate()
	return m.redither()
}

// adoptVolume shows the volume v of the display, and keeps a change that waits for enter. With v
// below 0, the display has no buzzer and the control goes away.
func (m *previewModel) adoptVolume(v float64) {
	isVolume := func(c *control) bool { return c.name == "volume" }
	switch {
	case v < 0:
		m.ctrls = slices.DeleteFunc(m.ctrls, isVolume)
		m.focus = min(m.focus, len(m.ctrls)-1)
	case !m.hasBuzzer():
		c := &control{name: "volume", key: "v", section: "♪ display", v: v, def: v, lo: 1, hi: opendisplay.MaxBuzzerVolume, step: 1, unit: "%"}
		c.bar.x = c.frac()
		m.ctrls = append(m.ctrls, c)
	default:
		c := m.ctrl("volume")
		if !c.changed() {
			c.v = v
		}
		c.def = v
	}
}

// poll gives the next tick of the link check. Each tick draws the header
// again, so that it shows a link that dropped with no send.
func (m *previewModel) poll() tea.Cmd { return m.after(time.Second, pollMsg{}) }

// say shows text in the status line. A bad text stays until the next key.
func (m *previewModel) say(text string, bad bool) {
	m.status, m.bad, m.action = text, bad, ""
	m.shown++
}

// warn shows problem and the next step action until the next key.
func (m *previewModel) warn(problem, action string) {
	m.say(problem, true)
	m.action = action
}

// errText gives the text of err for one screen line, with no package prefix.
func errText(err error) string {
	return termtext.Clean(strings.ReplaceAll(err.Error(), "opendisplay: ", ""))
}

// done runs ok, if set, and shows text for 5 s. A later text is not cleared early.
func (m *previewModel) done(text string, ok func()) tea.Cmd {
	if ok != nil {
		ok()
	}
	m.say(text, false)
	return m.after(5*time.Second, clearMsg{m.shown})
}

// key handles a key press and gives the command that follows, or nil.
func (m *previewModel) key(k tea.KeyPressMsg) tea.Cmd {
	// Step 1: clear an old error status
	if m.bad && !key.Matches(k, keys.quit) {
		m.status, m.bad = "", false
	}
	// Step 2: handle a setting letter
	if i := slices.IndexFunc(m.ctrls, func(c *control) bool { return c.key == k.String() }); i >= 0 {
		return m.letter(i)
	}
	// Step 3: find the direction
	c := m.ctrls[m.focus]
	dir := 1
	s := k.String()
	backward := s == "up" || s == "k" || s == "left" || s == "h"
	if backward {
		dir = -1
	}
	// Step 4: run the action of the key
	switch {
	case key.Matches(k, keys.quit):
		return tea.Quit
	case key.Matches(k, keys.choose):
		m.focus = (m.focus + dir + len(m.ctrls)) % len(m.ctrls)
	case key.Matches(k, keys.change):
		return m.changed(c.change(dir), c)
	case key.Matches(k, keys.reset):
		return m.changed(c.reset(), c)
	case key.Matches(k, keys.resetAll):
		return m.resetAll()
	case key.Matches(k, keys.enter):
		if c.pending() {
			return m.writeVolume(c)
		}
	case key.Matches(k, keys.zoom):
		m.zoom = !m.zoom
		if m.zoom && m.cur != nil {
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
			d := m.ctrl("dither")
			d.i = slices.Index(d.opts, m.cmp[i].label)
			m.compare, m.focus = false, 0
			return m.redither()
		}
	case key.Matches(k, keys.beep):
		return m.withLink("Beeping", func(l *link) (string, error) {
			return "Beep.", l.dev.Buzzer(0, payload.BuzzerSingleTone(2700, 80, 1))
		}, nil, "")
	case key.Matches(k, keys.send):
		return m.send()
	}
	return nil
}

// resetAll resets each setting and gives the command for a new preview, or nil.
func (m *previewModel) resetAll() (cmd tea.Cmd) {
	for _, c := range m.ctrls {
		if next := m.changed(c.reset(), c); next != nil {
			cmd = next
		}
	}
	return cmd
}

// letter goes to setting i. The letter of the selected list setting takes its
// next value.
func (m *previewModel) letter(i int) tea.Cmd {
	c := m.ctrls[i]
	if i == m.focus && c.opts != nil {
		return m.changed(c.change(1), c)
	}
	m.focus = i
	return nil
}

// changed gives the command for a new preview when did is true and c changes the image.
func (m *previewModel) changed(did bool, c *control) tea.Cmd {
	if !did || c.name == "volume" {
		return nil
	}
	return m.redither()
}

// writeVolume writes the volume c. It stays pending when the write fails.
func (m *previewModel) writeVolume(c *control) tea.Cmd {
	v := c.v
	return m.withLink("Writing the volume", func(l *link) (string, error) {
		return fmt.Sprintf("Volume %.0f%%.", v), setVolume(l, int(v))
	}, func() { c.def = v }, fmt.Sprintf("Volume not known: the write was stopped. To set it, run \"opendisplay volume -set %.0f\".\n", v))
}

// withLink runs fn on the link in the background and shows doing meanwhile;
// ok, if set, runs after a success. stopped is the line for a quit that cuts fn.
// It does nothing with no link, or while an action or a send runs.
func (m *previewModel) withLink(doing string, fn func(*link) (string, error), ok func(), stopped string) tea.Cmd {
	noFreeLink := m.sh == nil || m.acting || m.sending
	if noFreeLink {
		return nil
	}
	m.acting, m.stopped = true, stopped
	m.say(doing, false)
	sh, ctx := m.sh, m.ctx
	return m.onLink(func() tea.Msg {
		l, err := sh.open(ctx)
		if err != nil {
			return doneMsg{err: err}
		}
		defer sh.stop()
		now := linkValues(l)
		if now.err != nil {
			return doneMsg{err: now.err}
		}
		text, err := fn(l)
		return doneMsg{now: &now, text: text, err: cmp.Or(err, ctx.Err()), ok: ok}
	})
}

// send sends the current frame in the background. After a failed connect it
// connects again. It shows why it cannot send when there is no link or frame yet.
func (m *previewModel) send() tea.Cmd {
	// Step 1: refuse when not ready
	switch {
	case m.linkErr != nil:
		m.linkErr = nil
		return m.onLink(m.connect)
	case m.sh == nil:
		return m.done("The display is not connected yet.", nil)
	case m.cur == nil || !m.busy.IsZero():
		return m.done("Wait for the preview.", nil)
	case m.sending || m.acting:
		return nil
	}
	// Step 2: show the first stage
	m.sending, m.sendFrac, m.sendBar, m.stage = true, 0, spring{}, "sending"
	if m.sh.stale() {
		m.stage = "reconnecting"
	}
	m.say("", false)
	sh, ctx, f, t, post, state := m.sh, m.ctx, m.cur, m.t, m.post, &m.state
	return m.onLink(func() tea.Msg {
		// Step 3: open the link, and send nothing when it has another panel than the preview
		start := time.Now()
		l, err := sh.open(ctx)
		if err != nil {
			return sentMsg{err: err}
		}
		defer sh.stop()
		now := linkValues(l)
		switch {
		case now.err != nil:
			return sentMsg{err: now.err}
		case !reflect.DeepEqual(now.t, t):
			return sentMsg{now: &now, err: errNewPanel}
		}
		// Step 4: build the frame and send it
		fr, uo, left := opendisplay.Frame{Data: f.data}, now.uo, len(f.data)
		if now.zip {
			fr.Compressed = imaging.Compress(f.data)
		}
		uo.Rebooted = l.rebooted
		shown := -1
		uo.Progress = func(n, total int) {
			left = min(left, total-n)
			if pct := n * 100 / max(total, 1); pct != shown {
				shown = pct
				post(progMsg{n, total})
			}
		}
		res, err := l.dev.Update(f.idx, fr, state, uo)
		if err == nil {
			l.rebooted = false
		}
		return sentMsg{now: &now, res: res, d: time.Since(start), whole: left <= protocol.DefaultMaxFrame, err: err}
	})
}

var errNewPanel = errors.New("the panel settings of the display changed")

const resultUnknown = "Result not known: the display may show the new image."

// progress records n of total bytes sent. The refresh stage starts when all are out.
func (m *previewModel) progress(n, total int) {
	m.sendFrac, m.stage = float64(n)/float64(max(total, 1)), "sending"
	if n >= total {
		m.stage = "refreshing"
	}
}

// failText gives the status of a failed send and its hint. When the link was lost and the display
// can have the whole image, the result is not known, and there is no hint.
func (s sentMsg) failText() (text, action string) {
	lost := errors.Is(s.err, opendisplay.ErrDisconnected) || errors.Is(s.err, opendisplay.ErrTimeout) || errors.Is(s.err, opendisplay.ErrSessionLost)
	switch {
	case lost && s.whole:
		return resultUnknown, ""
	case s.err == errNewPanel:
		return "Nothing sent: " + s.err.Error() + ".", "look at the new image, then press s"
	}
	return "send failed: " + errText(s.err), hint(s.err)
}

// stopNote gives the line for a send or an action that ran at the quit, or "" with none.
// last is the result of closeLink: until then the job goes on.
func (m *previewModel) stopNote(last tea.Msg) string {
	if m.acting {
		return m.actionNote(last)
	}
	if !m.sending {
		return ""
	}
	sent, ended := last.(sentMsg)
	switch {
	case ended && sent.err == nil:
		return "The display shows the new image.\n"
	case last == (heldMsg{}) || sent.whole:
		return resultUnknown + "\n"
	}
	return "The send was stopped. The display keeps its old image.\n"
}

// actionNote is [previewModel.stopNote] for an action: its text when it worked, else m.stopped.
func (m *previewModel) actionNote(last tea.Msg) string {
	if act, ended := last.(doneMsg); ended && act.err == nil {
		return act.text + "\n"
	}
	return m.stopped
}

// animate moves the bars and the spinner one step and gives the next frame
// tick while something moves.
func (m *previewModel) animate() tea.Cmd {
	now := time.Now()
	dt := min(now.Sub(m.lastFrame).Seconds(), 1.0/30)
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
	if m.spinning() || m.waiting() {
		m.spin = uint(float64(now.UnixMilli()) / 80)
		moving = moving || m.motion
	}
	if !moving || m.animating {
		return nil
	}
	m.animating = true
	return m.after(time.Second/60, frameMsg(now))
}

// clampPan keeps the zoom pan inside the frame.
func (m *previewModel) clampPan() {
	if m.cur == nil {
		return
	}
	b := m.cur.view.Bounds()
	aw, ah := m.area()
	m.pan.X = min(max(m.pan.X, 0), b.Dx()-min(aw, b.Dx()))
	m.pan.Y = min(max(m.pan.Y, 0), b.Dy()-2*min(ah, b.Dy()/2))
}

// waiting reports whether a send waits for the link or the refresh, with no percent to show.
func (m *previewModel) waiting() bool { return m.sending && m.stage != "sending" }

// spinning reports whether a dither runs for more than 150 ms.
func (m *previewModel) spinning() bool {
	return !m.busy.IsZero() && time.Since(m.busy) > 150*time.Millisecond
}

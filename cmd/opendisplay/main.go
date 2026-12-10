// Command opendisplay is the CLI for OpenDisplay BLE e-paper displays.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/charmbracelet/x/term"
	"io"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/advert"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/protocol"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

type command struct {
	name     string
	args     string
	nargs    int
	summary  string
	details  string
	examples []string
	link     bool
	exts     []string
	flags    func(fs *flag.FlagSet) func(ctx context.Context, args []string, open opener) error
}

var commands = []*command{scanCmd, infoCmd, uploadCmd, buzzCmd, volumeCmd, exportCmd, writeCmd, rebootCmd, sleepCmd, rawCmd}

type link struct {
	dev      *opendisplay.Device
	conn     *ble.Conn
	f        ble.Found
	cfg      *config.Config
	rebooted bool
	closing  bool
}

type opener func(ctx context.Context) (*link, error)

func (l *link) config() (*config.Config, error) {
	if l.cfg == nil {
		st.stage("Reading config")
		raw, err := l.dev.ReadConfig()
		if err != nil {
			return nil, err
		}
		if l.cfg, err = config.Parse(raw, false); err != nil {
			return nil, err
		}
	}
	if s := l.cfg.Security; s != nil {
		l.dev.SetSessionTimeout(time.Duration(s.SessionTimeoutSeconds) * time.Second)
	}
	return l.cfg, nil
}

var stdout, stderr io.Writer = os.Stdout, os.Stderr

const mainHelp = `
The display: -d ADDRESS or NAME, else $OPENDISPLAY_DEVICE, else the only
display in range.
The key: -key-file FILE, else $OPENDISPLAY_KEY_FILE, else
~/.config/go-opendisplay/keys/AABBCCDDEEFF.key (the MAC without colons).
The file holds 32 hex characters. A display without encryption needs no key.
Exit status: 0 ok, 1 error, 2 usage error, 130 interrupted.

Run "opendisplay help COMMAND" to see the flags and examples of a command.
Run "opendisplay completion bash|zsh|fish" to print a shell completion script.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop)
	os.Exit(run(ctx, os.Args[1:]))
}

func run(ctx context.Context, args []string) int {
	err := dispatch(ctx, args)
	if err != nil && ctx.Err() != nil {
		st.stage("")
		fmt.Fprintln(stderr, "interrupted")
		return 130
	}
	return report(err)
}

func report(err error) int {
	st.stage("")
	if err == nil {
		return 0
	}
	if code, ok := errors.AsType[exitCode](err); ok {
		return int(code)
	}
	fmt.Fprintln(stderr, "error:", strings.ReplaceAll(err.Error(), "opendisplay: ", ""))
	if h := hint(err); h != "" {
		fmt.Fprintln(stderr, "hint:", h)
	}
	if _, ok := errors.AsType[*usageError](err); ok {
		return 2
	}
	return 1
}

func isHelp(s string) bool { return s == "help" || s == "-h" || s == "-help" || s == "--help" }

func dispatch(ctx context.Context, args []string) error {
	if len(args) == 0 || len(args) == 1 && isHelp(args[0]) {
		fmt.Fprint(stdout, "opendisplay controls OpenDisplay e-paper displays over Bluetooth LE.\n\n"+
			"Usage:\n  opendisplay COMMAND [flags] [arguments]\n\nCommands:\n")
		for _, c := range commands {
			fmt.Fprintf(stdout, "  %-14s %s\n", c.name, c.summary)
		}
		fmt.Fprint(stdout, mainHelp)
		return nil
	}
	name, rest := args[0], args[1:]
	if isHelp(name) {
		name, rest = args[1], []string{"-h"}
	}
	all := append(slices.Clip(commands), completionCmd)
	i := slices.IndexFunc(all, func(c *command) bool { return c.name == name })
	if i < 0 {
		h := `run "opendisplay help" to list the commands`
		if s := suggest(name, cmdNames(false)); s != "" {
			h = "did you mean " + s + "?"
		}
		return &usageError{fmt.Sprintf("unknown command %q", name), h}
	}
	c := all[i]
	if c.link {
		if code, ok, err := forward(ctx, c, rest, stdout, stderr, st.tty); ok {
			return cmp.Or(err, error(exitCode(code)))
		}
	}
	body, err := c.parse(rest, nil)
	if body != nil {
		err = body(ctx)
	}
	if ue, ok := errors.AsType[*usageError](err); ok && ue.hint == "" {
		ue.hint = `run "opendisplay help ` + c.name + `"`
	}
	return err
}

func (c *command) parse(args []string, open opener) (func(context.Context) error, error) {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var d *devFlags
	if c.link && open == nil {
		d = deviceFlags(fs)
	}
	body := c.flags(fs)
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Fprintf(stdout, "Usage: opendisplay %s %s\n\n%s\n", c.name, c.args, c.summary)
		if c.details != "" {
			fmt.Fprintf(stdout, "\n%s\n", c.details)
		}
		fmt.Fprintln(stdout, "\nFlags:")
		fs.SetOutput(stdout)
		fs.PrintDefaults()
		fmt.Fprintln(stdout, "\nExamples:")
		for _, e := range c.examples {
			fmt.Fprintln(stdout, "  "+e)
		}
		return nil, nil
	} else if err != nil {
		return nil, &usageError{msg: err.Error()}
	}
	if n := fs.NArg(); n != c.nargs {
		e := &usageError{msg: fmt.Sprintf("%s takes %d argument, got %d", c.name, c.nargs, n)}
		if c.nargs == 0 {
			e.msg = fmt.Sprintf("%s takes no arguments, got %d", c.name, n)
		}
		if n > c.nargs && strings.HasPrefix(fs.Arg(c.nargs), "-") {
			e.hint = "put the flags before the other arguments"
		}
		return nil, e
	}
	if d == nil {
		return func(ctx context.Context) error { return body(ctx, fs.Args(), open) }, nil
	}
	return func(ctx context.Context) error {
		var l *link
		defer func() {
			if l != nil {
				l.dev.Close()
			}
		}()
		return body(ctx, fs.Args(), func(ctx context.Context) (_ *link, err error) {
			l, err = d.connect(ctx)
			return l, err
		})
	}, nil
}

func cmdNames(linkOnly bool) []string {
	var names []string
	for _, c := range commands {
		if c.link || !linkOnly {
			names = append(names, c.name)
		}
	}
	return names
}

func suggest(name string, names []string) string {
	best, bestD, n := "", 3, 0
	for _, c := range names {
		switch d := distance(name, c); {
		case d < bestD:
			best, bestD, n = c, d, 1
		case d == bestD:
			n++
		}
	}
	if n != 1 {
		return ""
	}
	return best
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

type usageError struct{ msg, hint string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return &usageError{msg: fmt.Sprintf(format, a...)} }

var errNotFound = errors.New("display not found")

var chosen string

var sharedLink bool

func hint(err error) string {
	if ue, ok := errors.AsType[*usageError](err); ok {
		return ue.hint
	}
	ae, isAuth := errors.AsType[*protocol.AuthError](err)
	switch {
	case sharedLink:
		return "the display was connected before this command: another program, such as serve, may use the link. Stop it, or run the command through it"
	case errors.Is(err, opendisplay.ErrAuthRequired):
		mac := "MAC"
		if chosen != "" {
			mac = strings.ToUpper(strings.ReplaceAll(chosen, ":", ""))
		}
		return "this display needs its key. Put 32 hex characters in ~/.config/go-opendisplay/keys/" + mac + ".key, or pass -key-file"
	case errors.Is(err, opendisplay.ErrSessionLost):
		return "the display ended the encrypted session. Run the command again"
	case isAuth && ae.Status == protocol.AuthWrongKey, errors.Is(err, opendisplay.ErrIntegrity):
		return "the key file does not hold the key of this display"
	case errors.Is(err, errNotFound):
		return `run "opendisplay scan" to list the displays in range`
	case errors.Is(err, opendisplay.ErrTimeout):
		return "move closer, or the display may be asleep (press its button)"
	case errors.Is(err, opendisplay.ErrPanelBusy):
		return "the panel is busy with a refresh. Wait some seconds, then try again"
	case errors.Is(err, opendisplay.ErrNeedsMigration):
		return "this display needs a firmware 3.0 config migration. This tool cannot do it yet"
	}
	return ""
}

type status struct {
	tty  bool
	text string
}

func isTerminal(f *os.File) bool { return term.IsTerminal(f.Fd()) }

var st = &status{tty: isTerminal(os.Stderr)}

func (s *status) stage(text string) {
	if s.tty && text != s.text {
		fmt.Fprint(stderr, statusLine(text, len(s.text)))
		s.text = text
	}
}

func (s *status) println(line string) {
	cur := s.text
	s.stage("")
	fmt.Fprintln(stderr, line)
	s.stage(cur)
}

func statusLine(text string, prev int) string {
	pad := strings.Repeat(" ", max(0, prev-len(text)))
	if text == "" {
		return "\r" + pad + "\r"
	}
	return "\r" + text + pad
}

type devFlags struct {
	target, keyFile string
	claiming        bool
}

func deviceFlags(fs *flag.FlagSet) *devFlags {
	d := &devFlags{}
	fs.StringVar(&d.target, "d", "", "display `ADDRESS` or name (default $OPENDISPLAY_DEVICE, else the only display in range)")
	fs.StringVar(&d.target, "device", "", "same as -d `ADDRESS`")
	fs.StringVar(&d.keyFile, "key-file", "", "key `FILE` (default $OPENDISPLAY_KEY_FILE, else ~/.config/go-opendisplay/keys/MAC.key)")
	return d
}

func (d *devFlags) find(ctx context.Context) (ble.Found, error) {
	target := cmp.Or(d.target, os.Getenv("OPENDISPLAY_DEVICE"))
	st.stage("Scanning")
	if target == "" {
		sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		f, err := ble.FindOnly(sctx)
		if err = cmp.Or(ctx.Err(), err); err != nil {
			return f, onlyError(err)
		}
		chosen = f.Address
		st.println(fmt.Sprintf("Using %s (%s), the only display in range", f.Name, f.Address))
		return f, nil
	}
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	f, err := ble.Find(sctx, target)
	if err = cmp.Or(ctx.Err(), err); err != nil {
		if errors.Is(err, ble.ErrNotFound) || errors.Is(err, context.DeadlineExceeded) {
			return f, fmt.Errorf("%w: %s did not answer", errNotFound, target)
		}
		return f, err
	}
	chosen = f.Address
	return f, nil
}

func byRSSI(a, b ble.Found) int {
	return cmp.Or(cmp.Compare(b.RSSI, a.RSSI), cmp.Compare(a.Address, b.Address))
}

func onlyError(err error) error {
	if errors.Is(err, ble.ErrNotFound) {
		return fmt.Errorf("%w: no display answered in 5 s", errNotFound)
	}
	se, ok := errors.AsType[*ble.SeveralError](err)
	if !ok {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d displays are in range:", len(se.Found))
	for _, f := range se.Found {
		fmt.Fprintf(&b, "\n  %-12s %s  %d dBm", f.Name, f.Address, f.RSSI)
	}
	return &usageError{b.String(), "pass -d ADDRESS, or set OPENDISPLAY_DEVICE"}
}

func warnOpenKey(path string) {
	if runtime.GOOS == "windows" {
		return
	}
	if fi, err := os.Stat(path); err == nil && fi.Mode().Perm()&0o077 != 0 {
		fmt.Fprintln(stderr, "warning: other users can read the key file; run chmod 600 on it")
	}
}

// open connects to f and opens it with its key file. Only claim and unclaim
// (d.claiming) go on with an unclaimed display that has a key.
func (d *devFlags) open(ctx context.Context, f ble.Found) (*link, error) {
	// Step 1: Pick the key file; refuse a display that a name found but that has no key.
	explicit := cmp.Or(d.keyFile, os.Getenv("OPENDISPLAY_KEY_FILE"))
	if explicit == "" {
		if err := opendisplay.CheckNamed(cmp.Or(d.target, os.Getenv("OPENDISPLAY_DEVICE")), f.Address); err != nil {
			return nil, err
		}
	}
	path := cmp.Or(explicit, opendisplay.KeyPath(f.Address))
	_, kerr := os.Stat(path)
	if kerr == nil {
		warnOpenKey(path)
	}
	// Step 2: Connect and authenticate.
	st.stage("Connecting")
	conn, err := ble.Connect(f)
	if err != nil {
		return nil, err
	}
	sharedLink = conn.Shared()
	context.AfterFunc(ctx, func() { _ = conn.Close() })
	if kerr == nil {
		st.stage("Authenticating")
	}
	dev, promoted, err := opendisplay.OpenKeyFile(conn, explicit, f.Address)
	if promoted {
		st.println("The display has the key of the last rotation; the key file now holds it.")
	}
	if err != nil && !(d.claiming && errors.Is(err, opendisplay.ErrUnclaimed)) {
		_ = conn.Close()
		return nil, err
	}
	// Step 3: Read the reboot flag from the advert.
	a, err := advert.Parse(f.MSD)
	return &link{dev: dev, conn: conn, f: f, rebooted: err == nil && a.RebootFlag}, nil
}

func (d *devFlags) connect(ctx context.Context) (*link, error) {
	f, err := d.find(ctx)
	if err != nil {
		return nil, err
	}
	return d.open(ctx, f)
}

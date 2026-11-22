// Command opendisplay is the CLI for OpenDisplay BLE e-paper displays.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/protocol"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

// command is one subcommand. flags defines its flags on fs and returns the
// function that runs it with the positional arguments.
type command struct {
	name     string
	args     string // the usage line after the name
	nargs    int    // number of positional arguments
	summary  string
	details  string // more help text, or ""
	examples []string
	flags    func(fs *flag.FlagSet) func(ctx context.Context, args []string) error
}

var commands = []*command{scanCmd, infoCmd, uploadCmd, buzzCmd, exportCmd, writeCmd, rebootCmd, sleepCmd, rawCmd}

// Results go to stdout and status goes to stderr. Tests replace them.
var stdout, stderr io.Writer = os.Stdout, os.Stderr

const mainHelp = `
The display: -d ADDRESS or NAME, else $OPENDISPLAY_DEVICE, else the only
display in range.
The key: -key-file FILE, else $OPENDISPLAY_KEY_FILE, else
~/.config/go-opendisplay/keys/AABBCCDDEEFF.key (the MAC without colons).
The file holds 32 hex characters. A display without encryption needs no key.
Exit status: 0 ok, 1 error, 2 usage error, 130 interrupted.

Run "opendisplay help COMMAND" to see the flags and examples of a command.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop) // a second Ctrl-C kills the process
	os.Exit(run(ctx, os.Args[1:]))
}

// run runs a command line and returns the exit code.
func run(ctx context.Context, args []string) int {
	err := dispatch(ctx, args)
	st.stage("")
	switch {
	case err == nil:
		return 0
	case ctx.Err() != nil:
		fmt.Fprintln(stderr, "interrupted")
		return 130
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
	i := slices.IndexFunc(commands, func(c *command) bool { return c.name == name })
	if i < 0 {
		h := `run "opendisplay help" to list the commands`
		if s := suggest(name); s != "" {
			h = "did you mean " + s + "?"
		}
		return &usageError{fmt.Sprintf("unknown command %q", name), h}
	}
	c := commands[i]
	body, err := c.parse(rest)
	if body != nil {
		err = body(ctx)
	}
	if ue, ok := errors.AsType[*usageError](err); ok && ue.hint == "" {
		ue.hint = `run "opendisplay help ` + c.name + `"`
	}
	return err
}

// parse parses the flags of c. It returns nil, nil after it prints the help.
func (c *command) parse(args []string) (func(context.Context) error, error) {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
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
	return func(ctx context.Context) error { return body(ctx, fs.Args()) }, nil
}

// suggest returns the one command within edit distance 2 of name, or "".
func suggest(name string) string {
	best, bestD, n := "", 3, 0
	for _, c := range commands {
		switch d := distance(name, c.name); {
		case d < bestD:
			best, bestD, n = c.name, d, 1
		case d == bestD:
			n++
		}
	}
	if n != 1 {
		return ""
	}
	return best
}

// distance is the Levenshtein distance of a and b.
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

// usageError is a mistake on the command line. It exits with code 2.
type usageError struct{ msg, hint string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return &usageError{msg: fmt.Sprintf(format, a...)} }

var errNotFound = errors.New("display not found")

// chosen is the address of the display in use, for the key file hint.
var chosen string

// hint returns one line of advice for a known cause of err, or "".
func hint(err error) string {
	if ue, ok := errors.AsType[*usageError](err); ok {
		return ue.hint
	}
	ae, isAuth := errors.AsType[*protocol.AuthError](err)
	switch {
	case errors.Is(err, opendisplay.ErrAuthRequired):
		mac := "MAC"
		if chosen != "" {
			mac = strings.ToUpper(strings.ReplaceAll(chosen, ":", ""))
		}
		return "this display needs its key. Put 32 hex characters in ~/.config/go-opendisplay/keys/" + mac + ".key, or pass -key-file"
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

// status is the one status line on stderr. It shows only on a terminal.
type status struct {
	tty  bool
	text string
}

// isTerminal reports a character device that is not the null device.
// shortcut: other character devices (a serial port) still count; use an ioctl check if that matters.
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(fi, null)
}

var st = &status{tty: isTerminal(os.Stderr)}

// stage replaces the status line with text. An empty text clears it.
func (s *status) stage(text string) {
	if s.tty && text != s.text {
		fmt.Fprint(stderr, statusLine(text, len(s.text)))
		s.text = text
	}
}

// println prints a line above the status line.
func (s *status) println(line string) {
	cur := s.text
	s.stage("")
	fmt.Fprintln(stderr, line)
	s.stage(cur)
}

// statusLine returns the bytes that replace a status line of prev bytes with text.
func statusLine(text string, prev int) string {
	pad := strings.Repeat(" ", max(0, prev-len(text)))
	if text == "" {
		return "\r" + pad + "\r"
	}
	return "\r" + text + pad
}

// devFlags are the flags that choose a display and its key.
type devFlags struct{ target, keyFile string }

func deviceFlags(fs *flag.FlagSet) *devFlags {
	d := &devFlags{}
	fs.StringVar(&d.target, "d", "", "display `ADDRESS` or name (default $OPENDISPLAY_DEVICE, else the only display in range)")
	fs.StringVar(&d.target, "device", "", "same as -d `ADDRESS`")
	fs.StringVar(&d.keyFile, "key-file", "", "key `FILE` (default $OPENDISPLAY_KEY_FILE, else ~/.config/go-opendisplay/keys/MAC.key)")
	return d
}

// find scans for the display that the flags name, or for the only one in range.
func (d *devFlags) find(ctx context.Context) (ble.Found, error) {
	target := cmp.Or(d.target, os.Getenv("OPENDISPLAY_DEVICE"))
	wait := 20 * time.Second
	if target == "" {
		wait = 5 * time.Second
	}
	sctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	st.stage("Scanning")
	seen := map[string]ble.Found{}
	err := ble.Scan(sctx, func(f ble.Found) {
		seen[f.Address] = f
		if target != "" && matches(f, target) {
			cancel()
		}
	})
	if err = cmp.Or(ctx.Err(), err); err != nil {
		return ble.Found{}, err
	}
	f, err := pickDevice(target, slices.Collect(maps.Values(seen)))
	if err != nil {
		return f, err
	}
	chosen = f.Address
	if target == "" {
		st.println(fmt.Sprintf("Using %s (%s), the only display in range", f.Name, f.Address))
	}
	return f, nil
}

// byRSSI sorts the strongest display first.
func byRSSI(a, b ble.Found) int {
	return cmp.Or(cmp.Compare(b.RSSI, a.RSSI), cmp.Compare(a.Address, b.Address))
}

func matches(f ble.Found, target string) bool {
	return strings.EqualFold(f.Address, target) || f.Name == target
}

// pickDevice chooses a display from a scan. With a target it takes the match;
// without one it takes the only display, and several are a usage error.
func pickDevice(target string, seen []ble.Found) (ble.Found, error) {
	if target != "" {
		if i := slices.IndexFunc(seen, func(f ble.Found) bool { return matches(f, target) }); i >= 0 {
			return seen[i], nil
		}
		return ble.Found{}, fmt.Errorf("%w: %s did not answer", errNotFound, target)
	}
	switch len(seen) {
	case 0:
		return ble.Found{}, fmt.Errorf("%w: no display answered in 5 s", errNotFound)
	case 1:
		return seen[0], nil
	}
	slices.SortFunc(seen, byRSSI)
	var b strings.Builder
	fmt.Fprintf(&b, "%d displays are in range:", len(seen))
	for _, f := range seen {
		fmt.Fprintf(&b, "\n  %-12s %s  %d dBm", f.Name, f.Address, f.RSSI)
	}
	return ble.Found{}, &usageError{b.String(), "pass -d ADDRESS, or set OPENDISPLAY_DEVICE"}
}

// open connects to f and authenticates when a key exists. Ctrl-C closes the
// link, so a command that waits on the display returns at once.
func (d *devFlags) open(ctx context.Context, f ble.Found) (*opendisplay.Device, error) {
	key, err := opendisplay.LoadKey(cmp.Or(d.keyFile, os.Getenv("OPENDISPLAY_KEY_FILE")), f.Address)
	if err != nil {
		return nil, err
	}
	st.stage("Connecting")
	conn, err := ble.Connect(f)
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { _ = conn.Close() })
	if key != nil {
		st.stage("Authenticating")
	}
	dev, err := opendisplay.Open(conn, key)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return dev, nil
}

// connect finds and opens the display that the flags name.
func (d *devFlags) connect(ctx context.Context) (*opendisplay.Device, ble.Found, error) {
	f, err := d.find(ctx)
	if err != nil {
		return nil, f, err
	}
	dev, err := d.open(ctx, f)
	return dev, f, err
}

// readConfig reads and parses the device config, and applies its session timeout.
func readConfig(dev *opendisplay.Device) (*config.Config, error) {
	st.stage("Reading config")
	raw, err := dev.ReadConfig()
	if err != nil {
		return nil, err
	}
	c, err := config.Parse(raw, false)
	if err != nil {
		return nil, err
	}
	if c.Security != nil {
		dev.SetSessionTimeout(time.Duration(c.Security.SessionTimeoutSeconds) * time.Second)
	}
	return c, nil
}

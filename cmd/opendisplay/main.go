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
	"sync/atomic"
	"syscall"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/devicelock"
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

var commands = []*command{scanCmd, infoCmd, uploadCmd, buzzCmd, volumeCmd, exportCmd, backupCmd, writeCmd, rebootCmd, sleepCmd, rawCmd}

type link struct {
	dev      *opendisplay.Device
	conn     *ble.Conn
	f        ble.Found
	cfg      *config.Config
	rebooted bool
	closing  bool
}

type opener func(ctx context.Context) (*link, error)

// config gives the config of the display, read once per link, and sets the
// session timeout from it. It fails when the read or the parse fails.
func (l *link) config() (*config.Config, error) {
	if l.cfg == nil {
		st.stage("Reading config")
		c, err := l.dev.Config()
		if err != nil {
			return nil, err
		}
		l.cfg = c
	}
	if s := l.cfg.Security; s != nil {
		l.dev.SetSessionTimeout(time.Duration(s.SessionTimeoutSeconds) * time.Second)
	}
	return l.cfg, nil
}

var results = &resultWriter{w: os.Stdout}

var stdout, stderr io.Writer = lineWriter{results}, lineWriter{os.Stderr}

const pipeClosed = exitCode(141)

type resultWriter struct {
	w   io.Writer
	err error
}

// Write writes p and keeps the first error for the end of the command. A
// closed pipe gives pipeClosed, which ends the command with no text.
func (r *resultWriter) Write(p []byte) (int, error) {
	n, err := r.w.Write(p)
	if isClosedPipe(err) {
		err = pipeClosed
	}
	r.err = cmp.Or(r.err, err)
	return n, err
}

const mainHelp = `
The display: -d ADDRESS or NAME, else $OPENDISPLAY_DEVICE, else the only
display in range.
The key: -key-file FILE, else $OPENDISPLAY_KEY_FILE, else
~/.config/go-opendisplay/keys/AABBCCDDEEFF.key (the MAC without colons).
The file holds 32 hex characters. A display without encryption needs no key.
Exit status: 0 ok, 1 error, 2 usage error, 130 interrupted (Ctrl-C), 141
the reader of the output ended first.
Ctrl-C or SIGTERM stops the command and closes the link. A second one quits
at once. After SIGTERM, serve exits 0, and each other command ends by that
signal (a shell shows 143). A closed terminal (SIGHUP) stops it as SIGTERM does.

Run "opendisplay help COMMAND" to see the flags and examples of a command.
Run "opendisplay completion bash|zsh|fish" to print a shell completion script.
`

func main() { exit(run(stopContext(), os.Args[1:])) }

// stopSignals gives the signals that end each command: SIGTERM, and SIGHUP
// when the parent did not ignore it (nohup).
func stopSignals() []os.Signal {
	if signal.Ignored(syscall.SIGHUP) {
		return []os.Signal{syscall.SIGTERM}
	}
	return []os.Signal{syscall.SIGTERM, syscall.SIGHUP}
}

// stopContext gives the context that the first Ctrl-C or stop signal ends. It
// prints the stop line; a second Ctrl-C or SIGTERM ends the process.
func stopContext() context.Context {
	ctx, cancel := context.WithCancelCause(context.Background())
	sigs := make(chan os.Signal, 1)
	ends := stopSignals()
	signal.Notify(sigs, append(ends, os.Interrupt)...)
	signal.Notify(make(chan os.Signal, 1), append(ends[1:], syscall.SIGPIPE)...)
	said := make(chan struct{})
	go func() {
		sig := <-sigs
		signal.Stop(sigs)
		if sig != os.Interrupt {
			cancel(errTerminated)
			fmt.Fprint(os.Stderr, stoppingLine(isTerminal(os.Stderr), "send SIGTERM"))
		} else {
			cancel(nil)
			if !ownCtrlC.Load() {
				fmt.Fprint(os.Stderr, stoppingLine(isTerminal(os.Stderr), "press Ctrl-C"))
			}
		}
		close(said)
	}()
	waitStopping = func() { <-said }
	return ctx
}

var errTerminated = errors.New("terminated")

var (
	ownCtrlC     atomic.Bool
	waitStopping = func() {}
)

// stoppingLine gives the line that the first Ctrl-C or stop signal prints at once: the stop
// starts, and again quits. On a terminal it starts below the ^C or the status line.
func stoppingLine(tty bool, again string) string {
	line := "stopping (" + again + " again to quit at once)\n"
	if tty {
		return "\n" + line
	}
	return line
}

// run runs the command in args and gives its exit status: 130 after Ctrl-C,
// 143 after SIGTERM, and 0 for serve after SIGTERM.
func run(ctx context.Context, args []string) int {
	err := dispatch(ctx, args)
	err = cmp.Or(err, results.err)
	terminated := context.Cause(ctx) == errTerminated || errors.Is(err, errTerminated)
	interrupted := err != nil && ctx.Err() != nil
	if !terminated && !interrupted {
		return report(err)
	}
	if ctx.Err() != nil {
		waitStopping()
	}
	st.stage("")
	code, word := 130, "interrupted"
	if terminated {
		code, word = 143, "terminated"
	}
	if _, ok := errors.AsType[mustTell](err); ok {
		report(err)
	}
	if err != nil {
		fmt.Fprintln(stderr, word)
	}
	daemonStop := terminated && len(args) > 0 && args[0] == serveCmd.name
	if daemonStop {
		return 0
	}
	return code
}

type mustTell struct{ error }

// Unwrap gives the error that the user needs also after Ctrl-C.
func (e mustTell) Unwrap() error { return e.error }

// report prints err and its hint to stderr and gives the exit status: 0, 1,
// 2 for a usage error, or the code of an [exitCode].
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

// dispatch runs the command that args names, through serve if it takes the command.
// An unknown name gives a usage error.
func dispatch(ctx context.Context, args []string) error {
	// Step 1: print the command overview
	wantsOverview := len(args) == 0 || len(args) == 1 && isHelp(args[0])
	if wantsOverview {
		fmt.Fprint(stdout, "opendisplay controls OpenDisplay e-paper displays over Bluetooth LE.\n\n"+
			"Usage:\n  opendisplay COMMAND [flags] [arguments]\n\nCommands:\n")
		for _, c := range commands {
			fmt.Fprintf(stdout, "  %-14s %s\n", c.name, c.summary)
		}
		fmt.Fprint(stdout, mainHelp)
		return nil
	}
	// Step 2: find the command
	name, rest := args[0], args[1:]
	if isHelp(name) {
		name, rest = args[1], []string{"-h"}
	}
	if name == "-version" || name == "--version" {
		name = versionCmd.name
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
	// Step 3: run it, and give serve the files that only this process can use
	if c == uploadCmd && serving() {
		return withLocalFiles(ctx, rest, func(rest []string) error { return c.run(ctx, rest) })
	}
	return c.run(ctx, rest)
}

// run runs c through serve if it takes the command, else here.
func (c *command) run(ctx context.Context, rest []string) error {
	// Step 1: try to run through serve
	if c.link {
		if code, ok, err := forward(ctx, c, rest, stdout, stderr, st.tty); ok {
			if code != 0 {
				err = cmp.Or(err, error(exitCode(code)))
			}
			return err
		}
	}
	// Step 2: run it here
	body, err := c.parse(rest, nil)
	if body != nil {
		err = body(ctx)
	}
	if ue, ok := errors.AsType[*usageError](err); ok && ue.hint == "" {
		ue.hint = `run "opendisplay help ` + c.name + `"`
	}
	return err
}

// parse reads the flags and arguments of c and gives the body to run, or nil
// after a help flag. A link command with a nil open connects when the body asks, and
// closes the link at the end.
func (c *command) parse(args []string, open opener) (func(context.Context) error, error) {
	// Step 1: add the flags and parse them
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var d *devFlags
	if c.link && open == nil {
		d = deviceFlags(fs)
		d.again = c.name == "buzz"
	}
	body := c.flags(fs)
	err := fs.Parse(args)
	rest := fs.Args()
	wrongCount := err == nil && len(rest) != c.nargs
	if wrongCount && helpAfter(fs, args) {
		err = flag.ErrHelp
	}
	if errors.Is(err, flag.ErrHelp) {
		// Step 2: print the help
		c.printHelp(fs)
		return nil, nil
	} else if err != nil {
		return nil, &usageError{msg: err.Error()}
	}
	// Step 3: check the argument count
	if n := len(rest); wrongCount {
		e := &usageError{msg: fmt.Sprintf("%s takes %d argument, got %d", c.name, c.nargs, n)}
		if c.nargs == 0 {
			e.msg = fmt.Sprintf("%s takes no arguments, got %d", c.name, n)
		}
		if n > c.nargs && strings.HasPrefix(rest[c.nargs], "-") {
			e.hint = "put the flags before the other arguments"
		}
		return nil, e
	}
	// Step 4: give the body, with a link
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

// printHelp prints the usage, the flags in fs and the examples of c.
func (c *command) printHelp(fs *flag.FlagSet) {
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
}

// helpAfter reports whether args asks for help after an argument and before "--".
// fs parsed args with no error; helpAfter parses the rest and changes its values.
func helpAfter(fs *flag.FlagSet, args []string) bool {
	for fs.NArg() > 0 {
		read := args[:len(args)-fs.NArg()]
		if len(read) > 0 && read[len(read)-1] == "--" {
			return false
		}
		args = fs.Args()[1:]
		if err := fs.Parse(args); err != nil {
			return errors.Is(err, flag.ErrHelp)
		}
	}
	return false
}

// cmdNames gives the command names, or only those of link commands if linkOnly is true.
func cmdNames(linkOnly bool) []string {
	var names []string
	for _, c := range commands {
		if c.link || !linkOnly {
			names = append(names, c.name)
		}
	}
	return names
}

// suggest gives the one entry of names nearest to name within edit distance
// 2, or "" when there is none or a tie.
func suggest(name string, names []string) string {
	best, bestD, n := "", 3, 0
	for _, c := range names {
		if len(name) > len(c)+2 {
			continue
		}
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

// distance gives the Levenshtein distance of a and b in bytes.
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

var (
	errNotFound  = errors.New("display not found")
	errBluetooth = errors.New("cannot use Bluetooth")
)

const wrongKeyHint = "the key file does not hold the key of this display"

var chosen string

var sharedLink bool

// hint gives a next step for the user after err, or "".
func hint(err error) string {
	// Step 1: use the hint of a usage error
	if ue, ok := errors.AsType[*usageError](err); ok {
		return ue.hint
	}
	// Step 2: match the error to a hint
	ae, isAuth := errors.AsType[*protocol.AuthError](err)
	se, isSec2 := errors.AsType[*opendisplay.Sec2Error](err)
	keyRefused := isAuth && ae.Status == protocol.AuthWrongKey || isSec2 && se.Code == 0x07
	switch {
	case errors.Is(err, opendisplay.ErrAuthRequired):
		mac := "MAC"
		if chosen != "" {
			mac = strings.ToUpper(strings.ReplaceAll(chosen, ":", ""))
		}
		return "this display needs its key. Put 32 hex characters in ~/.config/go-opendisplay/keys/" + mac + ".key, or pass -key-file"
	case keyRefused:
		return wrongKeyHint
	case errors.Is(err, opendisplay.ErrClaimUnknown):
		return `run "opendisplay info" with the same flags. It opens the display only when the claim went through. When it reports unclaimed, run "opendisplay claim" again`
	case sharedLink && linkFault(err):
		return "the display was connected before this command: another program, such as serve, may use the link. Stop it, or run the command through it"
	case errors.Is(err, opendisplay.ErrSessionLost):
		return "the display ended the encrypted session. Run the command again"
	case errors.Is(err, opendisplay.ErrIntegrity):
		return wrongKeyHint
	case errors.Is(err, opendisplay.ErrDisconnected):
		return "move closer to the display, then run the command again"
	case errors.Is(err, errBluetooth):
		return bluetoothHint(runtime.GOOS, err.Error())
	case errors.Is(err, errNotFound):
		return `run "opendisplay scan" to list the displays in range`
	case errors.Is(err, opendisplay.ErrTimeout):
		return "move closer, or the display may be asleep (press its button)"
	case errors.Is(err, opendisplay.ErrPanelBusy):
		return "the panel is busy with a refresh. Wait some seconds, then try again"
	case errors.Is(err, opendisplay.ErrAcceptTimeout):
		return `run "opendisplay claim" again. When it asks, hold the button on the display within 60 s`
	case errors.Is(err, opendisplay.ErrNeedsMigration):
		return "this display needs a firmware 3.0 config migration. This tool cannot do it yet"
	}
	return ""
}

// linkFault reports whether another program on the same link can cause err: a
// lost link or session, no reply, or a reply that does not fit the command.
func linkFault(err error) bool {
	if _, refused := errors.AsType[*protocol.AuthError](err); refused {
		return true
	}
	lost := []error{opendisplay.ErrTimeout, opendisplay.ErrDisconnected, opendisplay.ErrSessionLost, opendisplay.ErrIntegrity}
	texts := []string{"decrypt response", "unexpected reply", "unexpected frame", "SEC2: fragment", "write to the display"}
	return slices.ContainsFunc(lost, func(e error) bool { return errors.Is(err, e) }) ||
		slices.ContainsFunc(texts, func(t string) bool { return strings.Contains(err.Error(), t) })
}

// bluetoothHint gives one step for the cause that the Bluetooth error text msg
// shows on the system goos, else a check of the Bluetooth setting of goos.
func bluetoothHint(goos, msg string) string {
	msg = strings.ToLower(msg)
	shows := func(texts ...string) bool {
		return slices.ContainsFunc(texts, func(t string) bool { return strings.Contains(msg, t) })
	}
	switch {
	case shows("the display does not offer it"):
		return `check the address with "opendisplay scan"`
	case shows("no answer from bluez in", "timeout on connect", "le-connection-abort-by-local"):
		return "move closer, press the button of the display, and check that no other device holds its link"
	case goos == "darwin":
		return "check that Bluetooth is on, and allow Bluetooth for the terminal app in System Settings, Privacy and Security, Bluetooth"
	case goos == "windows":
		return "switch Bluetooth on in Settings, and switch airplane mode off"
	case shows("not ready", "powered off", "not powered", "not-powered"):
		return `switch the adapter on with "bluetoothctl power on". If rfkill blocks it, run "rfkill unblock bluetooth"`
	case shows("hci0 does not exist"):
		return `connect a Bluetooth adapter, then check that "bluetoothctl list" shows it`
	case shows("org.bluez was not provided", "dbus-org.bluez.service", "activation request failed: unknown unit"):
		return `start the Bluetooth service with "sudo systemctl enable --now bluetooth"`
	case shows("in progress", "scan was stopped unexpectedly"):
		return `close other Bluetooth programs, then try again. If the error stays, run "sudo systemctl restart bluetooth"`
	}
	return "check that Bluetooth is on, then try again. If the error stays, switch Bluetooth off and on"
}

type status struct {
	tty  bool
	text string
}

func isTerminal(f *os.File) bool { return term.IsTerminal(f.Fd()) }

var st = &status{tty: isTerminal(os.Stderr)}

// stage shows text on the status line of a terminal. An empty text clears the line.
func (s *status) stage(text string) {
	if s.tty && text != s.text {
		prev := len(s.text)
		s.text = ""
		fmt.Fprint(stderr, statusLine(text, prev))
		s.text = text
	}
}

type lineWriter struct{ io.Writer }

// Write clears the status line, then writes p, so that no print joins a status text.
func (w lineWriter) Write(p []byte) (int, error) {
	st.stage("")
	return w.Writer.Write(p)
}

// println prints line on stderr above the status line.
func (s *status) println(line string) {
	cur := s.text
	s.stage("")
	fmt.Fprintln(stderr, line)
	s.stage(cur)
}

// statusLine gives the terminal text that puts text over a status line of
// prev characters.
func statusLine(text string, prev int) string {
	pad := strings.Repeat(" ", max(0, prev-len(text)))
	if text == "" {
		return "\r" + pad + "\r"
	}
	return "\r" + text + pad
}

type devFlags struct {
	target, keyFile string
	key             []byte
	claiming        bool
	strict          bool
	again           bool
}

// deviceFlags adds -d, -device and -key-file to fs and gives the values they set.
func deviceFlags(fs *flag.FlagSet) *devFlags {
	d := &devFlags{}
	fs.StringVar(&d.target, "d", "", "display `ADDRESS` or name (default $OPENDISPLAY_DEVICE, else the display of the only key file, else the only display in range)")
	fs.StringVar(&d.target, "device", "", "same as -d `ADDRESS`")
	fs.StringVar(&d.keyFile, "key-file", "", "key `FILE` (default $OPENDISPLAY_KEY_FILE, else ~/.config/go-opendisplay/keys/MAC.key)")
	return d
}

// strictFlags is deviceFlags for a command that writes a key or a config: with no address,
// it uses only the one display in range, and never picks that of the only key file.
func strictFlags(fs *flag.FlagSet) *devFlags {
	d := deviceFlags(fs)
	d.strict = true
	fs.Lookup("d").Usage = "display `ADDRESS` or name (default $OPENDISPLAY_DEVICE, else the only display in range)"
	return d
}

// userKeyFile gives the key file that the user named, or "" for the default one.
func (d *devFlags) userKeyFile() string {
	return cmp.Or(d.keyFile, os.Getenv("OPENDISPLAY_KEY_FILE"))
}

// find takes the device lock and scans for the display of -d or $OPENDISPLAY_DEVICE,
// else for the one of the only key file or the only one in range. It fails with
// errDeviceBusy, errNotFound, errBluetooth, or a usage error for several.
func (d *devFlags) find(ctx context.Context) (ble.Found, error) {
	sharedLink = false
	if err := holdDeviceLock(devicelock.Path()); err != nil {
		if servedDisplay != "" {
			err = serveHoldsError(servedDisplay)
		}
		return ble.Found{}, err
	}
	target := cmp.Or(d.target, os.Getenv("OPENDISPLAY_DEVICE"))
	st.stage("Scanning")
	var f ble.Found
	var err error
	if ownKeyChooses := target == "" && d.userKeyFile() == "" && !d.strict; ownKeyChooses {
		f, err = ble.FindDefault(ctx)
	} else {
		f, err = ble.FindTarget(ctx, target)
	}
	switch {
	case err == nil:
		chosen = f.Address
		if target == "" {
			st.println(fmt.Sprintf("Using %s (%s)", f.Name, f.Address))
		}
		return f, nil
	case target == "":
		return f, onlyError(err)
	case errors.Is(err, ble.ErrNotFound) || errors.Is(err, context.DeadlineExceeded):
		return f, fmt.Errorf("%w: %s did not answer", errNotFound, target)
	}
	return f, fmt.Errorf("%w: %w", errBluetooth, err)
}

// byRSSI orders displays by the strongest signal first, then by address.
func byRSSI(a, b ble.Found) int {
	return cmp.Or(cmp.Compare(b.RSSI, a.RSSI), cmp.Compare(a.Address, b.Address))
}

// onlyError turns the error of a scan for the only display into errNotFound,
// a usage error that lists the displays in range, or else errBluetooth.
func onlyError(err error) error {
	if errors.Is(err, ble.ErrNotFound) {
		return fmt.Errorf("%w: no display answered in 20 s", errNotFound)
	}
	se, ok := errors.AsType[*ble.SeveralError](err)
	if !ok {
		return fmt.Errorf("%w: %w", errBluetooth, err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d displays are in range:", len(se.Found))
	for _, f := range se.Found {
		fmt.Fprintf(&b, "\n  %-12s %s  %d dBm", f.Name, f.Address, f.RSSI)
	}
	return &usageError{b.String(), "pass -d ADDRESS, or set OPENDISPLAY_DEVICE"}
}

// warnOpenKey warns when other users can read the key file at path. It does nothing on Windows.
func warnOpenKey(path string) {
	if runtime.GOOS == "windows" {
		return
	}
	if fi, err := os.Stat(path); err == nil && fi.Mode().Perm()&0o077 != 0 {
		fmt.Fprintln(stderr, "warning: other users can read the key file; run chmod 600 on it")
	}
}

// readKeyPipe keeps the key of path in d.key when path is a pipe or a device: it
// gives the key one time, and shell and serve can connect again.
func (d *devFlags) readKeyPipe(ctx context.Context, path string) error {
	fileOrDone := path == "" || d.key != nil || !ownPath(path)
	if fileOrDone {
		return nil
	}
	var key []byte
	err := unlessDone(ctx, func() (err error) {
		key, err = opendisplay.LoadKey(path, "")
		return err
	})
	if err == nil {
		d.key = key
	}
	return err
}

// open connects to f and opens it with its key file. The end of ctx stops the
// connect, the end of life closes the link. The key commands (d.claiming) also
// keep the link of an unclaimed display.
func (d *devFlags) open(ctx, life context.Context, f ble.Found) (*link, error) {
	// Step 1: choose and check the key file
	explicit, target := d.userKeyFile(), cmp.Or(d.target, os.Getenv("OPENDISPLAY_DEVICE"))
	path := cmp.Or(explicit, opendisplay.KeyPath(f.Address))
	_, kerr := os.Stat(path)
	if kerr == nil {
		warnOpenKey(path)
	}
	if explicit == "" {
		if err := opendisplay.CheckNamed(target, f.Address); err != nil {
			return nil, err
		}
	}
	if err := d.readKeyPipe(ctx, explicit); err != nil {
		return nil, err
	}
	// Step 2: connect and authenticate
	st.stage("Connecting")
	linked := false
	o, err := ble.OpenWith(ctx, f, ble.OpenOptions{
		Target:        target,
		KeyPath:       explicit,
		Key:           d.key,
		KeepUnclaimed: d.claiming,
		Connected: func(c *ble.Conn) {
			linked, sharedLink = true, c.Shared()
			context.AfterFunc(life, func() { _ = c.Close() })
			if kerr == nil {
				st.stage("Authenticating")
			}
		},
	})
	// Step 3: report the result
	switch {
	case err != nil && !linked:
		return nil, fmt.Errorf("%w: %w", errBluetooth, err)
	case err != nil && o.Promoted:
		return nil, fmt.Errorf("the display has the key of the last rotation, kept as the key file with .new added: %w", err)
	case err != nil:
		return nil, err
	case o.Promoted:
		st.println("The display has the key of the last rotation; the key file now holds it.")
	}
	return &link{dev: o.Device, conn: o.Conn, f: f, rebooted: o.Conn.Found().Rebooted()}, nil
}

// connect finds the display and opens it. The end of ctx closes the link.
func (d *devFlags) connect(ctx context.Context) (*link, error) {
	used, _ := os.Stat(devicelock.Path())
	f, err := d.find(ctx)
	if err != nil {
		return nil, err
	}
	l, err := d.open(ctx, ctx, f)
	if again := d.again && used != nil && time.Since(used.ModTime()) < 500*time.Millisecond && err == nil; again {
		l.dev.Close()
		return d.open(ctx, ctx, f)
	}
	return l, err
}

package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/cr2007/go-opendisplay/devicelock"
)

var serveCmd = &command{
	name: "serve", args: "[flags]",
	summary: "Hold the link, and run the commands of other calls on it.",
	details: `serve connects once, then waits on a Unix socket:
$XDG_RUNTIME_DIR/opendisplay.sock, else /run/user/UID/opendisplay.sock, else
opendisplay.sock in the folder opendisplay-UID of the temp folder (mode 0700).
While it runs, info, upload, buzz, volume, export-config, backup-config, reboot,
sleep and raw use its link, so they skip the connect (5 to 9 s). serve holds
the device lock, so a command for another display fails until serve stops.
Windows has no device lock: there the command connects on its own.
Commands run one at a time, in the folder of the caller. Ctrl-C in the
caller stops its command. Ctrl-C in serve stops serve.
A lost link connects again before the next command.`,
	examples: []string{"opendisplay serve", "opendisplay serve -d OD123456"},
	flags:    serveFlags,
}

func init() { commands = append(commands, serveCmd) }

var serveShell = connectShell

// serveFlags gives the body of serve. It takes the device lock, then the
// socket, connects once, and runs the calls of other processes until ctx ends.
func serveFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	d := deviceFlags(fs)
	return func(ctx context.Context, _ []string, _ opener) error {
		if err := d.pinKeyFile(); err != nil {
			return err
		}
		path, err := socketPath(true)
		if err != nil {
			return err
		}
		if serving() {
			return fmt.Errorf("serve already runs on %s", path)
		}
		if err := holdDeviceLock(devicelock.Path()); err != nil {
			return err
		}
		ln, err := listenSocket(path)
		if err != nil {
			return err
		}
		defer ln.Close()
		// Step 1: Connect. After a failure, the calls that wait go their own way.
		s, err := serveShell(ctx, d)
		if err != nil {
			freeDeviceLock()
			refuseWaiting(ln)
			return err
		}
		defer func() { s.l.dev.Close() }()
		s.served, s.held = true, s.l.f
		fmt.Fprintf(stderr, "Serving %s on %s. Ctrl-C stops.\n", cmp.Or(s.held.Name, s.held.Address), path)
		return s.serveOn(ctx, ln)
	}
}

// serveOn runs the calls that come on ln, one at a time, until ctx ends.
// It fails when ln fails before that.
func (s *shell) serveOn(ctx context.Context, ln net.Listener) error {
	context.AfterFunc(ctx, func() { ln.Close() })
	due := time.Now().Add(keepAlive)
	for {
		c, err := acceptUntil(ln, due)
		switch {
		case err == nil:
			s.handle(ctx, c)
		case ctx.Err() != nil:
			fmt.Fprintln(stderr, "Stopped.")
			return nil
		case errors.Is(err, os.ErrDeadlineExceeded):
			s.keep(ctx)
			due = time.Now().Add(keepAlive)
		default:
			return fmt.Errorf("serve: %w", err)
		}
	}
}

// keep sends one read on the open link, so that the firmware does not drop it. It leaves a
// lost link alone, and a display on battery that has a deep sleep time.
func (s *shell) keep(ctx context.Context) {
	l := s.l
	if s.stale() {
		return
	}
	defer context.AfterFunc(ctx, func() { _ = l.conn.Close() })()
	c, err := l.config()
	st.stage("")
	if err != nil {
		return
	}
	p := c.Power
	sleeps := p != nil && p.PowerMode == 1 && p.DeepSleepTimeSeconds > 0
	if !sleeps {
		_, _ = l.dev.ReadMSD()
	}
}

// acceptUntil gives the next call on ln. It fails with os.ErrDeadlineExceeded at end.
func acceptUntil(ln net.Listener, end time.Time) (net.Conn, error) {
	if l, ok := ln.(interface{ SetDeadline(time.Time) error }); ok {
		_ = l.SetDeadline(end)
	}
	return ln.Accept()
}

// pinKeyFile makes the key file of the flag or of $OPENDISPLAY_KEY_FILE
// absolute, so that a reconnect after a request changes the folder still finds it.
func (d *devFlags) pinKeyFile() (err error) {
	if d.keyFile = cmp.Or(d.keyFile, os.Getenv("OPENDISPLAY_KEY_FILE")); d.keyFile != "" {
		d.keyFile, err = filepath.Abs(d.keyFile)
	}
	return err
}

var runUserRoot = "/run/user"

// socketPath gives the serve socket in $XDG_RUNTIME_DIR, else /run/user/UID, else
// opendisplay-UID of the temp folder (made when create is true). The folder must be private.
func socketPath(create bool) (string, error) {
	d := os.Getenv("XDG_RUNTIME_DIR")
	if run := filepath.Join(runUserRoot, strconv.Itoa(os.Getuid())); d == "" && exists(run) {
		d = run
	}
	if d == "" {
		d = filepath.Join(os.TempDir(), fmt.Sprintf("opendisplay-%d", os.Getuid()))
		if create {
			if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
				return "", err
			}
		}
	}
	if err := privateDir(d); err != nil {
		return "", err
	}
	return filepath.Join(d, "opendisplay.sock"), nil
}

// exists reports whether there is a file at path.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// serving reports whether a serve answers on its socket.
func serving() bool {
	c, err := dial()
	if err == nil {
		c.Close()
	}
	return err == nil
}

// dial connects to the socket of serve.
func dial() (net.Conn, error) {
	path, err := socketPath(false)
	if err != nil {
		return nil, err
	}
	return dialSocket(path)
}

var dialUnix = net.DialTimeout

// dialSocket connects to the serve socket at path. It refuses a socket of
// another user: in the shared temp folder, anyone can make one.
func dialSocket(path string) (net.Conn, error) {
	if !ownSocket(path) {
		return nil, fmt.Errorf("%s is missing or belongs to another user", path)
	}
	return dialUnix("unix", path, time.Second)
}

// listenSocket listens on the serve socket path and replaces a stale socket
// of this user. It fails when serve runs or the socket is of another user.
func listenSocket(path string) (net.Listener, error) {
	ln, err := listenPrivate(path)
	if err != nil {
		fi, serr := os.Lstat(path)
		if serr != nil || fi.Mode().Type() != os.ModeSocket {
			return nil, err
		}
		if !ownSocket(path) {
			return nil, fmt.Errorf("%s belongs to another user", path)
		}
		if c, derr := dialSocket(path); derr == nil {
			c.Close()
			return nil, fmt.Errorf("serve already runs on %s", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
		if ln, err = listenPrivate(path); err != nil {
			return nil, err
		}
	}
	return ln, nil
}

// refuseWaiting answers the calls that wait for serve with "other", so that
// each one connects on its own. It takes the queued calls and those that
// arrive in the next 100 ms.
func refuseWaiting(ln net.Listener) {
	if l, ok := ln.(interface{ SetDeadline(time.Time) error }); ok {
		_ = l.SetDeadline(time.Now().Add(100 * time.Millisecond))
	}
	for c, err := ln.Accept(); err == nil; c, err = ln.Accept() {
		_ = c.SetReadDeadline(time.Now().Add(requestTimeout))
		_ = json.NewDecoder(io.LimitReader(c, maxFrame)).Decode(&request{})
		_ = writeFrame(timedConn{c}, frameOther, nil)
		c.Close()
	}
}

var requestTimeout = 5 * time.Second

var keepAlive = time.Minute

var writeTimeout = 5 * time.Second

var readAgain = time.Second

type timedConn struct{ net.Conn }

// Write writes p within writeTimeout.
func (c timedConn) Write(p []byte) (int, error) {
	_ = c.SetWriteDeadline(time.Now().Add(writeTimeout))
	n, err := c.Conn.Write(p)
	if err != nil {
		_ = c.Close()
	}
	return n, err
}

// Read reads into p and starts the read again each readAgain, so that it also
// ends when Windows loses the close of the other side for a read that waits.
func (c timedConn) Read(p []byte) (int, error) {
	for {
		_ = c.SetReadDeadline(time.Now().Add(readAgain))
		n, err := c.Conn.Read(p)
		if n > 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
			return n, err
		}
	}
}

type request struct {
	Args   []string
	Cwd    string
	TTY    bool
	Target string
	Umask  *int `json:",omitempty"`
}

const (
	maxFrame     = 1 << 20
	frameOut     = 'o'
	frameErr     = 'e'
	frameExit    = 'x'
	frameOther   = 'n'
	frameVersion = 'v'
)

// writeFrame writes typ, the length of p as 4 big-endian bytes, then p.
func writeFrame(w io.Writer, typ byte, p []byte) error {
	_, err := w.Write(append(binary.BigEndian.AppendUint32([]byte{typ}, uint32(len(p))), p...))
	return err
}

type frameWriter struct {
	w   io.Writer
	typ byte
}

// Write sends p in frames of at most maxFrame bytes.
func (f frameWriter) Write(p []byte) (int, error) {
	for n := 0; ; {
		k := min(len(p)-n, maxFrame)
		if err := writeFrame(f.w, f.typ, p[n:n+k]); err != nil {
			return n, err
		}
		if n += k; n == len(p) {
			return n, nil
		}
	}
}

// readFrame reads one frame from r. It refuses a frame over maxFrame bytes.
func readFrame(r *bufio.Reader) (byte, []byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(h[1:])
	if n > maxFrame {
		return 0, nil, fmt.Errorf("frame of %d bytes is over the limit", n)
	}
	p := make([]byte, n)
	_, err := io.ReadFull(r, p)
	return h[0], p, err
}

// clientGone reports whether the client of c closed it while its request
// waited. The request is all that a client sends, so a live one sends nothing.
func clientGone(c net.Conn) bool {
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Millisecond))
	defer c.SetReadDeadline(time.Time{})
	_, err := io.Copy(io.Discard, c)
	return !errors.Is(err, os.ErrDeadlineExceeded)
}

// handle runs the request on c on the held link and sends the output and the
// exit status on c. It refuses a request for another display.
func (s *shell) handle(ctx context.Context, c net.Conn) {
	defer c.Close()
	var req request
	_ = c.SetReadDeadline(time.Now().Add(requestTimeout))
	if err := json.NewDecoder(io.LimitReader(c, maxFrame)).Decode(&req); err != nil || len(req.Args) == 0 {
		return
	}
	if req.Target != "" && !s.held.Matches(req.Target) {
		_ = writeFrame(timedConn{c}, frameOther, []byte(cmp.Or(s.held.Name, s.held.Address)))
		return
	}
	if clientGone(c) {
		return
	}
	// Step 1: Run it with the output on c and the umask of the caller; a close of c is Ctrl-C.
	defer setUmask(req.Umask)()
	oldOut, oldErr, oldTTY := stdout, stderr, st.tty
	w := timedConn{c}
	_ = writeFrame(w, frameVersion, []byte(clientVersion()))
	stdout, stderr = lineWriter{frameWriter{w, frameOut}}, lineWriter{frameWriter{w, frameErr}}
	st.tty, st.text = req.TTY, ""
	err := os.Chdir(req.Cwd)
	if err == nil {
		sigs := make(chan os.Signal, 1)
		go func() {
			_, _ = io.Copy(io.Discard, w)
			sigs <- os.Interrupt
		}()
		defer context.AfterFunc(ctx, func() {
			select {
			case sigs <- os.Interrupt:
			default:
			}
		})()
		_, err = s.execArgs(req.Args, sigs)
	}
	code := 130
	switch {
	case !errors.Is(err, context.Canceled):
		code = report(err)
	case ctx.Err() != nil:
		code = report(errors.New("serve stopped before the command ended"))
	}
	stdout, stderr, st.tty, st.text = oldOut, oldErr, oldTTY, ""
	_ = writeFrame(w, frameExit, []byte{byte(code)})
}

// forward runs c with args through serve. ok is false when no serve takes
// it; the caller then runs it on its own link.
func forward(ctx context.Context, c *command, args []string, out, errOut io.Writer, tty bool) (code int, ok bool, err error) {
	// Step 1: check the command line
	servedDisplay = ""
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	d := deviceFlags(fs)
	c.flags(fs)
	if fs.Parse(args) != nil || fs.NArg() != c.nargs {
		return 0, false, nil
	}
	// Step 2: build the request
	req := request{Args: []string{c.name}, TTY: tty, Target: cmp.Or(d.target, os.Getenv("OPENDISPLAY_DEVICE")), Umask: umask()}
	fs.Visit(func(f *flag.Flag) {
		forwarded := f.Name != "d" && f.Name != "device" && f.Name != "key-file"
		if forwarded {
			req.Args = append(req.Args, "-"+f.Name+"="+f.Value.String())
		}
	})
	req.Args = append(append(req.Args, "--"), fs.Args()...)
	if req.Cwd, err = os.Getwd(); err != nil {
		return 0, false, nil
	}
	// Step 3: send it to serve
	conn, err := dial()
	if err != nil {
		return 0, false, nil
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	missed := "started. Run the command again"
	lost := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("serve closed the link before the command " + missed)
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return 0, true, lost()
	}
	// Step 4: copy the output until the exit code
	r := bufio.NewReader(timedConn{conn})
	serveVersion := ""
	for {
		typ, p, err := readFrame(r)
		if err != nil {
			return 0, true, lost()
		}
		missed = "ended"
		switch typ {
		case frameVersion:
			serveVersion = string(p)
		case frameOut:
			out.Write(p)
		case frameErr:
			errOut.Write(p)
		case frameOther:
			servedDisplay = string(p)
			return 0, false, nil
		case frameExit:
			if len(p) == 1 {
				hintOtherBuild(errOut, p[0], serveVersion)
				noteKeyFile(errOut, d.keyFile)
				return int(p[0]), true, nil
			}
		}
	}
}

// noteKeyFile says that serve did not use the -key-file of the call.
func noteKeyFile(errOut io.Writer, file string) {
	if file != "" {
		fmt.Fprintln(errOut, "note: serve opened the display with its own key and did not use -key-file")
	}
}

// hintOtherBuild adds a line to a usage error (exit 2) from a serve of another
// build or with no version frame. Its flags can differ from those of this program.
func hintOtherBuild(errOut io.Writer, code byte, serveVersion string) {
	if code == 2 && serveVersion != clientVersion() {
		fmt.Fprintf(errOut, "hint: serve runs %s, not %s: restart serve\n", cmp.Or(serveVersion, "an older build"), clientVersion())
	}
}

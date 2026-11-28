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
	"net"
	"os"
	"path/filepath"
	"time"
)

var serveCmd = &command{
	name: "serve", args: "[flags]",
	summary: "Hold the link, and run the commands of other calls on it.",
	details: `serve connects once, then waits on a Unix socket:
$XDG_RUNTIME_DIR/opendisplay.sock, else opendisplay-UID.sock in the temp
folder. While it runs, info, upload, buzz, volume, export-config, reboot,
sleep and raw use its link, so they skip the connect (5 to 9 s). A command
for another display connects on its own, as usual.
Commands run one at a time, in the folder of the caller. Ctrl-C in the
caller stops its command. Ctrl-C in serve stops serve.
A lost link connects again before the next command.`,
	examples: []string{"opendisplay serve", "opendisplay serve -d OD123456"},
	flags:    serveFlags,
}

func init() { commands = append(commands, serveCmd) }

func serveFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	d := deviceFlags(fs)
	return func(ctx context.Context, _ []string, _ opener) error {
		path := socketPath()
		ln, err := listenSocket(path)
		if err != nil {
			return err
		}
		defer ln.Close()
		s, err := connectShell(ctx, d)
		if err != nil {
			return err
		}
		defer func() { s.l.dev.Close() }()
		s.served, s.held = true, s.l.f
		fmt.Fprintf(stderr, "Serving %s on %s. Ctrl-C stops.\n", cmp.Or(s.held.Name, s.held.Address), path)
		context.AfterFunc(ctx, func() { ln.Close() })
		for {
			c, err := ln.Accept()
			if err != nil {
				break
			}
			s.handle(c)
		}
		fmt.Fprintln(stderr, "Stopped.")
		return nil
	}
}

// socketPath is where serve listens and where the other calls look for it.
func socketPath() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "opendisplay.sock")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("opendisplay-%d.sock", os.Getuid()))
}

// serving reports a serve that answers on the socket.
func serving() bool {
	c, err := net.DialTimeout("unix", socketPath(), time.Second)
	if err == nil {
		c.Close()
	}
	return err == nil
}

// listenSocket listens on path with mode 0600. A socket file that no serve
// answers on is left from a crash, so it is replaced.
func listenSocket(path string) (net.Listener, error) {
	ln, err := net.Listen("unix", path)
	if err != nil {
		fi, serr := os.Lstat(path)
		if serr != nil || fi.Mode().Type() != os.ModeSocket {
			return nil, err
		}
		if c, derr := net.DialTimeout("unix", path, time.Second); derr == nil {
			c.Close()
			return nil, fmt.Errorf("serve already runs on %s", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
		if ln, err = net.Listen("unix", path); err != nil {
			return nil, err
		}
	}
	// shortcut: in the temp folder, others can connect until the chmod; set a umask first if that matters.
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// requestTimeout is how long serve waits for the whole request of a client.
var requestTimeout = 5 * time.Second

// request is one command line that a client sends to serve.
type request struct {
	Args   []string // the command and its flags, without the device flags
	Cwd    string   // the folder of the caller
	TTY    bool     // stderr of the caller is a terminal
	Target string   // the display that the caller asks for, or ""
}

// Frame types from serve to the client. A frame is the type, a big-endian
// uint32 length and the data.
const (
	frameOut   = 'o' // stdout data
	frameErr   = 'e' // stderr data
	frameExit  = 'x' // one byte: the exit code; the last frame
	frameOther = 'n' // serve holds another display; the client connects itself
)

func writeFrame(w io.Writer, typ byte, p []byte) error {
	_, err := w.Write(append(binary.BigEndian.AppendUint32([]byte{typ}, uint32(len(p))), p...))
	return err
}

// frameWriter sends what a command prints to the client.
type frameWriter struct {
	w   io.Writer
	typ byte
}

func (f frameWriter) Write(p []byte) (int, error) {
	if err := writeFrame(f.w, f.typ, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// handle runs the request on c. The command prints to the client, and the
// client closing c stops the command.
func (s *shell) handle(c net.Conn) {
	defer c.Close()
	var req request
	// serve takes one client at a time, so a client that stops half way
	// through its request must not hold the others.
	_ = c.SetReadDeadline(time.Now().Add(requestTimeout))
	if err := json.NewDecoder(c).Decode(&req); err != nil || len(req.Args) == 0 {
		return // a probe from serving, or not a client
	}
	_ = c.SetReadDeadline(time.Time{})
	if req.Target != "" && !matches(s.held, req.Target) {
		_ = writeFrame(c, frameOther, nil)
		return
	}
	oldOut, oldErr, oldTTY := stdout, stderr, st.tty
	stdout, stderr, st.tty, st.text = frameWriter{c, frameOut}, frameWriter{c, frameErr}, req.TTY, ""
	// shortcut: Chdir is process-wide; fine while serve runs one request at a time.
	err := os.Chdir(req.Cwd)
	if err == nil {
		sigs := make(chan os.Signal, 1)
		go func() {
			_, _ = io.Copy(io.Discard, c) // returns when the client goes
			sigs <- os.Interrupt
		}()
		_, err = s.execArgs(req.Args, sigs)
	}
	code := 130
	if !errors.Is(err, context.Canceled) {
		code = report(err)
	}
	stdout, stderr, st.tty, st.text = oldOut, oldErr, oldTTY, ""
	_ = writeFrame(c, frameExit, []byte{byte(code)})
}

// forward runs link command c through a running serve and copies its output
// to out and errOut. ok is false when the flags have an error, no serve
// answers, or serve holds another display: then the caller runs c itself.
func forward(ctx context.Context, c *command, args []string, out, errOut io.Writer, tty bool) (code int, ok bool, err error) {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	d := deviceFlags(fs)
	c.flags(fs)
	if fs.Parse(args) != nil || fs.NArg() != c.nargs {
		return 0, false, nil
	}
	req := request{Args: []string{c.name}, TTY: tty, Target: cmp.Or(d.target, os.Getenv("OPENDISPLAY_DEVICE"))}
	fs.Visit(func(f *flag.Flag) {
		if f.Name != "d" && f.Name != "device" && f.Name != "key-file" {
			req.Args = append(req.Args, "-"+f.Name+"="+f.Value.String())
		}
	})
	req.Args = append(append(req.Args, "--"), fs.Args()...)
	if req.Cwd, err = os.Getwd(); err != nil {
		return 0, false, nil
	}
	conn, err := net.DialTimeout("unix", socketPath(), time.Second)
	if err != nil {
		return 0, false, nil
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return 0, true, err
	}
	r := bufio.NewReader(conn)
	for {
		var h [5]byte
		_, err := io.ReadFull(r, h[:])
		p := make([]byte, binary.BigEndian.Uint32(h[1:]))
		if err == nil {
			_, err = io.ReadFull(r, p)
		}
		if err != nil {
			if ctx.Err() != nil {
				return 0, true, ctx.Err()
			}
			return 0, true, errors.New("serve closed the link before the command ended")
		}
		switch h[0] {
		case frameOut:
			out.Write(p)
		case frameErr:
			errOut.Write(p)
		case frameOther:
			return 0, false, nil
		case frameExit:
			if len(p) == 1 {
				return int(p[0]), true, nil
			}
		}
	}
}

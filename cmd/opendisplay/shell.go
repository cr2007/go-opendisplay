package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"

	"github.com/cr2007/go-opendisplay/transport/ble"
)

var shellCmd = &command{
	name: "shell", args: "[flags]",
	summary: "Connect once and run commands on the same link.",
	details: `Type a command with its flags, as after "opendisplay": upload, buzz,
volume, info, reboot, sleep, raw, export-config or backup-config.
Quotes keep spaces in an argument. A backslash before a space or a quote
keeps it as text.
"help" lists the commands and "help COMMAND" shows one.
"exit", "quit" or Ctrl-D ends the shell.
Ctrl-C stops the command that runs. At the prompt, Ctrl-C clears the line.
A lost link connects again before the next command that needs the display.
With no terminal on stdin, the shell reads one command per line, shows no
prompt and stops at the first error. For example:
  printf 'buzz\nupload photo.png\n' | opendisplay shell`,
	examples: []string{"opendisplay shell", "opendisplay shell -d OD123456"},
	flags:    shellFlags,
}

func init() { commands = append(commands, shellCmd) }

// shellFlags gives the body of shell. It runs the commands of stdin on one
// link, and connects again after a drop, a cancel or a restart of the display.
func shellFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	d := deviceFlags(fs)
	return func(ctx context.Context, _ []string, _ opener) error {
		if serving() {
			return usagef("serve runs: run the commands without the shell, and they use its link")
		}
		s, err := connectShell(ctx, d)
		if err != nil {
			return err
		}
		defer func() { s.l.dev.Close() }()
		if s.tty = isTerminal(os.Stdin); s.tty {
			s.prompt = cmp.Or(s.l.f.Name, s.l.f.Address) + "> "
		} else {
			s.base = ctx
		}
		return s.run(os.Stdin)
	}
}

// connectShell opens the display and reads its config. It sets d.target to the address,
// so that a reconnect finds the same display.
func connectShell(ctx context.Context, d *devFlags) (*shell, error) {
	s := &shell{d: d, base: context.WithoutCancel(ctx)}
	s.open = s.reopen
	f, err := d.find(ctx)
	if err != nil {
		return nil, err
	}
	if s.l, err = d.open(ctx, s.base, f); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = s.l.conn.Close() })
	if _, err = s.l.config(); !stop() {
		err = ctx.Err()
	}
	if err != nil {
		s.l.dev.Close()
		return nil, err
	}
	d.target = f.Address
	st.stage("")
	return s, nil
}

type shell struct {
	d      *devFlags
	base   context.Context
	l      *link
	tty    bool
	prompt string
	open   opener

	served  bool
	held    ble.Found
	planned bool
	ended   bool
	stop    func() bool
}

// stale reports whether the next open connects again: after a drop, a cancel
// or a restart of the display.
func (s *shell) stale() bool { return s.planned || s.l.closing || s.l.conn.Closed() }

// reopen gives the link for the next command. It connects again after a drop,
// a cancel or a restart of the display, and closes the link when ctx ends.
func (s *shell) reopen(ctx context.Context) (*link, error) {
	stale := s.stale()
	if stale {
		if !s.planned && !s.l.closing {
			st.println("Link lost. Reconnecting.")
		}
		_ = s.l.conn.Close()
		f, err := s.d.find(ctx)
		if err != nil {
			return nil, err
		}
		l, err := s.d.open(ctx, context.WithoutCancel(s.base), f)
		if err != nil {
			return nil, err
		}
		s.l, s.planned = l, false
	}
	l := s.l
	s.stop = context.AfterFunc(ctx, func() { _ = l.conn.Close() })
	if stale {
		if _, err := l.config(); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// run runs the commands of in until exit, the end of in or the end of s.base.
// With no terminal it stops at the first error and gives it.
func (s *shell) run(in io.Reader) error {
	// Step 1: read lines in the background
	lines, readErr := make(chan string), make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			lines <- sc.Text()
		}
		s.ended = true
		readErr <- sc.Err()
		close(lines)
	}()
	// Step 2: catch Ctrl-C and the stop signals on a terminal
	sigs, ends := make(chan os.Signal, 1), make(chan os.Signal, 1)
	term, stop := context.WithCancel(s.base)
	defer stop()
	if s.tty {
		signal.Notify(sigs, os.Interrupt)
		defer signal.Stop(sigs)
		ownCtrlC.Store(true)
		defer ownCtrlC.Store(false)
		signal.Notify(ends, stopSignals()...)
		defer signal.Stop(ends)
		go endOnSignal(term, stop, ends, sigs)
	}
	base := s.base
	defer func() { s.base = base }()
	s.base = term
	// Step 3: run each line
	for {
		line, end, err := s.next(lines, readErr, sigs)
		if !end && term.Err() == nil {
			end, err = s.exec(line, sigs)
		}
		switch {
		case term.Err() != nil:
			return cmp.Or(context.Cause(base), errTerminated)
		case results.err != nil:
			return results.err
		case end:
			return err
		case err == nil:
		case !s.tty:
			return err
		case errors.Is(err, context.Canceled):
			fmt.Fprintln(stderr, "interrupted")
		default:
			report(err)
		}
	}
}

// endOnSignal calls stop at the first signal of ends. Before that, it gives the default
// actions back, so a second signal ends the process.
func endOnSignal(ctx context.Context, stop func(), ends, sigs chan os.Signal) {
	select {
	case <-ends:
		signal.Stop(ends)
		signal.Stop(sigs)
		waitStopping()
		stop()
	case <-ctx.Done():
	}
}

// next shows the prompt and gives the next line. end is true at the end of
// the input. Ctrl-C at the prompt gives an empty line.
func (s *shell) next(lines <-chan string, readErr <-chan error, sigs <-chan os.Signal) (line string, end bool, err error) {
	if !s.ended {
		fmt.Fprint(stderr, s.prompt)
	}
	select {
	case l, ok := <-lines:
		if !ok {
			if err := <-readErr; err != nil {
				return "", true, fmt.Errorf("read the input: %w", err)
			}
			if s.tty {
				fmt.Fprintln(stderr)
			}
			return "", true, nil
		}
		select {
		case <-sigs:
		default:
		}
		return l, false, nil
	case <-sigs:
		fmt.Fprintln(stderr)
		return "", false, nil
	case <-s.base.Done():
		return "", true, nil
	}
}

// exec splits line and runs it. done is true for exit and quit.
func (s *shell) exec(line string, sigs <-chan os.Signal) (done bool, err error) {
	args, err := splitLine(line)
	if err != nil || len(args) == 0 {
		return false, err
	}
	return s.execArgs(args, sigs)
}

// execArgs runs the command in args. done is true for exit and quit. It
// fails with a usage error for an unknown command.
func (s *shell) execArgs(args []string, sigs <-chan os.Signal) (done bool, err error) {
	// Step 1: handle exit and help
	name, rest := args[0], args[1:]
	switch {
	case name == "exit" || name == "quit":
		return true, nil
	case name == "help" && len(rest) == 0:
		fmt.Fprintln(stdout, "Commands:")
		for _, c := range commands {
			if c.link {
				fmt.Fprintf(stdout, "  %-14s %s\n", c.name, c.summary)
			}
		}
		fmt.Fprintf(stdout, "  %-14s %s\n  %-14s %s\n", "help COMMAND", "Show the flags of a command.", "exit", "End the shell (also quit or Ctrl-D).")
		return false, nil
	case name == "help":
		name, rest = rest[0], []string{"-h"}
	}
	// Step 2: find the link command
	i := slices.IndexFunc(commands, func(c *command) bool { return c.link && c.name == name })
	if i < 0 {
		h := `type "help" to list the commands`
		if sg := suggest(name, append(cmdNames(true), "help", "exit", "quit")); sg != "" {
			h = "did you mean " + sg + "?"
		}
		return false, &usageError{fmt.Sprintf("unknown command %q", name), h}
	}
	c := commands[i]
	// Step 3: refuse a path that would block the shell or serve
	if err := s.checkPaths(c.name, rest); err != nil {
		return false, err
	}
	// Step 4: run it and add a hint
	body, err := c.parse(rest, s.open)
	if body != nil {
		err = s.runBody(body, sigs)
	}
	if ue, ok := errors.AsType[*usageError](err); ok && ue.hint == "" {
		ue.hint = `type "help ` + c.name + `"`
		if s.served {
			ue.hint = `run "opendisplay help ` + c.name + `"`
		}
	}
	return false, err
}

// runBody runs body until it ends. Ctrl-C cancels it; then it gives
// context.Canceled, and the next command connects again.
func (s *shell) runBody(body func(context.Context) error, sigs <-chan os.Signal) error {
	ctx, cancel := context.WithCancel(s.base)
	defer cancel()
	res := make(chan error, 1)
	go func() { res <- body(ctx) }()
	var err error
	for wait := true; wait; {
		select {
		case err = <-res:
			wait = false
		case <-sigs:
			cancel()
		}
	}
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	st.stage("")
	if ctx.Err() != nil {
		s.planned = true
		return context.Canceled
	}
	return err
}

// splitLine splits s into arguments at blanks outside quotes. It fails for
// an open quote.
func splitLine(s string) ([]string, error) {
	// Step 1: set up the scan state
	var out []string
	var cur strings.Builder
	var quote rune
	inArg := false
	rs := []rune(s)
	// Step 2: read each character
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		// Step 2.1: take an escaped character
		escapesNext := r == '\\' && i+1 < len(rs) && escaped(rs[i+1], quote)
		if escapesNext {
			i++
			cur.WriteRune(rs[i])
			inArg = true
			continue
		}
		// Step 2.2: handle quotes and blanks
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '"' || r == '\'':
			quote, inArg = r, true
		case r == ' ' || r == '\t':
			if inArg {
				out, inArg = append(out, cur.String()), false
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	// Step 3: check quotes and keep the last argument
	if quote != 0 {
		return nil, usagef("the line has an open %c quote", quote)
	}
	if inArg {
		out = append(out, cur.String())
	}
	return out, nil
}

// escaped reports whether a backslash keeps next as text in quote (0 for none).
func escaped(next, quote rune) bool {
	switch quote {
	case 0:
		return strings.ContainsRune(" \t\"'", next)
	case '"':
		return next == '"'
	}
	return false
}

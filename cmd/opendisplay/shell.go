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
info, reboot, sleep, raw or export-config. Quotes keep spaces in an argument.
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

// shellCmd refers to commands, so it joins the list here, not in its initializer.
func init() { commands = append(commands, shellCmd) }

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
		}
		return s.run(os.Stdin)
	}
}

// connectShell finds the display, opens the link and reads the config.
func connectShell(ctx context.Context, d *devFlags) (*shell, error) {
	// Ctrl-C ends the main ctx, so the link and the commands use base.
	s := &shell{d: d, base: context.WithoutCancel(ctx)}
	s.open = s.reopen
	f, err := d.find(ctx)
	if err != nil {
		return nil, err
	}
	if s.l, err = d.open(s.base, f); err != nil {
		return nil, err
	}
	if _, err = s.l.config(); err == nil {
		err = ctx.Err() // Ctrl-C during the handshake
	}
	if err != nil {
		s.l.dev.Close()
		return nil, err
	}
	d.target = f.Address // a reconnect finds the same display
	st.stage("")
	return s, nil
}

// shell runs command lines on one link.
type shell struct {
	d      *devFlags
	base   context.Context
	l      *link
	tty    bool
	prompt string
	open   opener // gives the link to each command; tests replace it

	served  bool        // serve runs the commands for other calls
	held    ble.Found   // the display of serve
	planned bool        // the last command ended the link on purpose
	stop    func() bool // ends the Ctrl-C hook of the running command
}

// reopen returns the link, and connects again if it is closed. Ctrl-C
// during the command closes the link, so the command returns at once.
func (s *shell) reopen(ctx context.Context) (*link, error) {
	if s.planned || s.l.conn.Closed() {
		if !s.planned {
			st.println("Link lost. Reconnecting.")
		}
		_ = s.l.conn.Close()
		f, err := s.d.find(ctx)
		if err != nil {
			return nil, err
		}
		l, err := s.d.open(s.base, f)
		if err != nil {
			return nil, err
		}
		l.cfg, s.l, s.planned = s.l.cfg, l, false
		if _, err := l.config(); err != nil { // applies the session timeout again
			return nil, err
		}
	}
	l := s.l
	s.stop = context.AfterFunc(ctx, func() { _ = l.conn.Close() })
	return l, nil
}

// run reads command lines from in until exit or the end of the input.
func (s *shell) run(in io.Reader) error {
	lines, readErr := make(chan string), make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			lines <- sc.Text()
		}
		readErr <- sc.Err() // a line too long for the scanner is an error, not the end
		close(lines)
	}()
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt)
	defer signal.Stop(sigs)
	for {
		fmt.Fprint(stderr, s.prompt)
		var line string
		select {
		case l, ok := <-lines:
			if !ok {
				if err := <-readErr; err != nil {
					return fmt.Errorf("read the input: %w", err)
				}
				if s.tty {
					fmt.Fprintln(stderr)
				}
				return nil
			}
			line = l
			// A Ctrl-C typed before this line belongs to the prompt, not to the command.
			select {
			case <-sigs:
			default:
			}
		case <-sigs:
			fmt.Fprintln(stderr) // the terminal drops the typed text
			continue
		}
		done, err := s.exec(line, sigs)
		if done {
			return nil
		}
		if err == nil {
			continue
		}
		if !s.tty {
			return err
		}
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(stderr, "interrupted")
		} else {
			report(err)
		}
	}
}

// exec runs one command line. done is true for exit and quit.
func (s *shell) exec(line string, sigs <-chan os.Signal) (done bool, err error) {
	args, err := splitLine(line)
	if err != nil || len(args) == 0 {
		return false, err
	}
	return s.execArgs(args, sigs)
}

// execArgs runs one command line, split into its arguments.
func (s *shell) execArgs(args []string, sigs <-chan os.Signal) (done bool, err error) {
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
	i := slices.IndexFunc(commands, func(c *command) bool { return c.link && c.name == name })
	if i < 0 {
		h := `type "help" to list the commands`
		if sg := suggest(name, append(cmdNames(true), "help", "exit", "quit")); sg != "" {
			h = "did you mean " + sg + "?"
		}
		return false, &usageError{fmt.Sprintf("unknown command %q", name), h}
	}
	c := commands[i]
	if c.name == "upload" && len(rest) > 0 && rest[len(rest)-1] == "-" {
		return false, usagef("upload cannot read the image from stdin in the shell or through serve; pass a file")
	}
	body, err := c.parse(rest, s.open)
	if body != nil {
		err = s.runBody(c, body, sigs)
	}
	if ue, ok := errors.AsType[*usageError](err); ok && ue.hint == "" {
		ue.hint = `type "help ` + c.name + `"`
		if s.served {
			ue.hint = `run "opendisplay help ` + c.name + `"`
		}
	}
	return false, err
}

// runBody runs a command. Ctrl-C cancels it and closes the link.
func (s *shell) runBody(c *command, body func(context.Context) error, sigs <-chan os.Signal) error {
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
	if err == nil && (c.name == "reboot" || c.name == "sleep") {
		s.planned = true
	}
	return err
}

// splitLine splits a command line at spaces and tabs. Single or double
// quotes keep spaces in an argument, as in "C6/8 E6/8".
// shortcut: no backslash escapes; add them if a file name needs a quote.
func splitLine(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	var quote rune
	inArg := false
	for _, r := range s {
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
	if quote != 0 {
		return nil, usagef("the line has an open %c quote", quote)
	}
	if inArg {
		out = append(out, cur.String())
	}
	return out, nil
}

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
	"github.com/godbus/dbus/v5"

	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

type endRun struct {
	cmd        *exec.Cmd
	in         io.WriteCloser
	outR, errR *os.File
	out, err   *lockedBuffer
	held       chan struct{}
	free       func()
	mu         sync.Mutex
	events     []string
	lastWrite  time.Time
}

// startEndRun starts the CLI on a fake BlueZ that holds the first call of method
// until free or a Disconnect. stdout and stderr are two pipes, read into out and err.
func startEndRun(t *testing.T, method string, args ...string) *endRun {
	t.Helper()
	s := bluezsim.Start(t, small.config())
	release, held := make(chan struct{}), make(chan struct{})
	r := &endRun{out: &lockedBuffer{}, err: &lockedBuffer{}, held: held}
	r.free = sync.OnceFunc(func() { close(release) })
	gone := make(chan struct{})
	drop := sync.OnceFunc(func() { close(gone) })
	var calls atomic.Int32
	s.Hook(func(_ uint32, m string) *dbus.Error {
		switch m {
		case "Disconnect":
			drop()
		case "WriteValue":
			r.mu.Lock()
			r.lastWrite = time.Now()
			r.mu.Unlock()
		}
		if m != method || calls.Add(1) != 1 {
			return nil
		}
		close(held)
		select {
		case <-release:
			return nil
		case <-gone:
			return dbus.NewError("org.bluez.Error.Failed", []any{"Not connected"})
		}
	})
	r.watch(s)
	r.cmd = cliOn(t, s)(append(args[:1:1], append([]string{"-d", bluezsim.Address}, args[1:]...)...)...)
	pipe := func(b *lockedBuffer) (*os.File, *os.File) {
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		go func() { _, _ = io.Copy(b, pr) }()
		t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
		return pr, pw
	}
	var outW, errW *os.File
	r.outR, outW = pipe(r.out)
	r.errR, errW = pipe(r.err)
	r.cmd.Stdout, r.cmd.Stderr = outW, errW
	var err error
	if r.in, err = r.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_, _ = outW.Close(), errW.Close()
	kill := time.AfterFunc(slow*30*time.Second, func() { _ = r.cmd.Process.Kill() })
	t.Cleanup(func() { kill.Stop(); r.free() })
	return r
}

// watch records the BlueZ events of s in r.
func (r *endRun) watch(s *bluezsim.Sim) {
	s.Log(func(_ uint32, what string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.events = append(r.events, what)
	})
}

// linkLeft waits until the process left the D-Bus, and reports whether its
// last link event is a connect.
func (r *endRun) linkLeft() bool {
	for deadline := time.Now().Add(slow * 5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		r.mu.Lock()
		events := slices.Clone(r.events)
		r.mu.Unlock()
		if slices.Contains(events, "gone") {
			links := slices.DeleteFunc(events, func(e string) bool { return e != "connect" && e != "disconnect" })
			return len(links) == 0 || links[len(links)-1] == "connect"
		}
	}
	return true
}

// closeReader closes the pipe end r and waits until no process holds a copy of it. A
// parallel fork can hold one until its exec, and a write then still works.
func closeReader(r *os.File) {
	raw, err := r.SyscallConn()
	if err != nil {
		panic(err)
	}
	var w *os.File
	cerr := raw.Control(func(fd uintptr) { w, err = os.OpenFile(fmt.Sprintf("/proc/self/fd/%d", fd), os.O_WRONLY, 0) })
	_ = r.Close()
	if err := errors.Join(cerr, err); err != nil {
		panic(err)
	}
	defer w.Close()
	ep, err := syscall.EpollCreate1(syscall.EPOLL_CLOEXEC)
	if err != nil {
		panic(err)
	}
	defer syscall.Close(ep)
	if err := syscall.EpollCtl(ep, syscall.EPOLL_CTL_ADD, int(w.Fd()), &syscall.EpollEvent{}); err != nil {
		panic(err)
	}
	n := 0
	for start := time.Now(); n < 1 && time.Since(start) < slow*5*time.Second; {
		n, _ = syscall.EpollWait(ep, make([]syscall.EpollEvent, 1), 100)
	}
	if n < 1 {
		panic("a process keeps the pipe open")
	}
}

type ending struct {
	name  string
	apply func(r *endRun)
}

var endings = []ending{
	{"SIGINT", func(r *endRun) { _ = r.cmd.Process.Signal(syscall.SIGINT) }},
	{"SIGTERM", func(r *endRun) { _ = r.cmd.Process.Signal(syscall.SIGTERM) }},
	{"SIGHUP twice", func(r *endRun) {
		_ = r.cmd.Process.Signal(syscall.SIGHUP)
		time.Sleep(20 * time.Millisecond)
		_ = r.cmd.Process.Signal(syscall.SIGHUP)
	}},
	{"closed stdout", func(r *endRun) { closeReader(r.outR); r.free() }},
	{"closed stderr", func(r *endRun) { closeReader(r.errR); r.free() }},
}

// wantEnd gives the end of a command as ProcessState prints it. An upload has no
// result on stdout. A drop at the write of reboot and sleep is success (ADR 4).
func wantEnd(command, state, end string) string {
	sent := state == "reply" && (command == "reboot" || command == "sleep")
	switch {
	case sent && end == "SIGINT":
		return "exit status 0"
	case command == "serve":
		return "exit status 0"
	case end == "SIGINT":
		return "exit status 130"
	case end == "SIGTERM" || end == "SIGHUP twice":
		return "signal: terminated"
	case end == "closed stdout" && command != "upload":
		return "exit status 141"
	}
	return "exit status 0"
}

// check waits for the end of the process and compares it with the rule: a
// Disconnect before the end, the end in 5 s, the wanted status and no error text.
// A closed pipe does not stop an upload, so its 5 s start at the last write.
func (r *endRun) check(t *testing.T, command, state, end string) {
	t.Helper()
	start := time.Now()
	_ = r.cmd.Wait()
	ended, text := time.Now(), r.err.String()
	r.mu.Lock()
	if strings.HasPrefix(end, "closed") && r.lastWrite.After(start) {
		start = r.lastWrite
	}
	r.mu.Unlock()
	took := ended.Sub(start)
	if left := r.linkLeft(); left {
		t.Errorf("%v: BlueZ got no Disconnect, so the display stays connected\n%s", r.cmd.ProcessState, text)
	}
	if got, want := r.cmd.ProcessState.String(), wantEnd(command, state, end); got != want || took > slow*5*time.Second {
		t.Errorf("%s after %v, want %s in 5 s\n%s", got, took, want, text)
	}
	if strings.Contains(text, "error:") {
		t.Errorf("the end printed an error:\n%s", text)
	}
}

func TestEachEndClosesTheLink(t *testing.T) {
	t.Parallel()
	image, dir := stripes(t, small, "a.png"), t.TempDir()
	for _, args := range [][]string{{"info"}, {"info", "-json"}, {"buzz"}, {"volume"}, {"raw", "-cmd", "0043"},
		{"upload", image}, {"export-config"}, {"reboot"}, {"sleep", "-s", "60"}} {
		for state, method := range map[string]string{"connect": "StartNotify", "reply": "WriteValue"} {
			for _, e := range endings {
				name := fmt.Sprintf("%s, %s, %s", strings.Join(args[:min(2, len(args))], " "), state, e.name)
				name = strings.ReplaceAll(name, image, "")
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					args := slices.Clone(args)
					if args[0] == "export-config" {
						args = append(args, fmt.Sprintf("%s/%s %s.json", dir, state, e.name))
					}
					r := startEndRun(t, method, args...)
					select {
					case <-r.held:
					case <-time.After(slow * 20 * time.Second):
						t.Fatalf("no %s\n%s", method, r.err)
					}
					e.apply(r)
					r.check(t, args[0], state, e.name)
				})
			}
		}
	}
}

func TestEachEndClosesAnIdleLink(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"serve", "shell"} {
		for _, e := range endings {
			t.Run(command+", "+e.name, func(t *testing.T) {
				t.Parallel()
				r := startEndRun(t, "", command)
				if command == "serve" {
					waitFor(t, r.err, "Serving")
				} else {
					_, _ = io.WriteString(r.in, "help\n")
					waitFor(t, r.out, "exit  ")
				}
				e.apply(r)
				closed := strings.HasPrefix(e.name, "closed")
				switch {
				case closed && command == "serve":
					_ = r.cmd.Process.Signal(syscall.SIGINT)
				case closed:
					_, _ = io.WriteString(r.in, "help\n")
					_ = r.in.Close()
				}
				r.check(t, command, "idle", e.name)
			})
		}
	}
}

func TestEachSignalEndsThePreview(t *testing.T) {
	t.Parallel()
	image := stripes(t, mono, "s.png")
	for _, held := range []string{"", "StartNotify"} {
		for _, sigs := range [][]syscall.Signal{{syscall.SIGINT}, {syscall.SIGTERM}, {syscall.SIGHUP, syscall.SIGHUP}} {
			t.Run(fmt.Sprintf("held %q, %v", held, sigs), func(t *testing.T) {
				t.Parallel()
				// Step 1: Start the preview, and wait for the link or for the held call.
				s, r := bluezsim.Start(t, mono.config()), &endRun{}
				waits, gone := make(chan struct{}, 8), make(chan struct{})
				drop := sync.OnceFunc(func() { close(gone) })
				t.Cleanup(drop)
				s.Hook(func(_ uint32, m string) *dbus.Error {
					switch m {
					case "Disconnect":
						drop()
					case held:
						waits <- struct{}{}
						<-gone
						return dbus.NewError("org.bluez.Error.Failed", []any{"Not connected"})
					}
					return nil
				})
				r.watch(s)
				cmd := cliOn(t, s)("preview", "-image", "blocks", "-no-motion", "-d", bluezsim.Address, image)
				term := tuitest.StartT(t, cmd.Args, tuitest.WithSize(120, 36), tuitest.WithEnv(cmd.Env...))
				if held == "" {
					if err := term.WaitForText("to  "+bluezsim.Name, slow*20*time.Second); err != nil {
						t.Fatalf("%v\n%s", err, term.Screen().Text())
					}
				} else {
					<-waits
				}
				// Step 2: Send the signals. The preview must end in 5 s and close its link.
				for _, sig := range sigs {
					_ = syscall.Kill(term.Pid(), sig)
				}
				if _, err := term.WaitExit(slow * 5 * time.Second); err != nil {
					t.Fatalf("%v\n%s", err, term.Screen().Text())
				}
				if r.linkLeft() {
					end, _ := term.ExitStatus()
					t.Errorf("%v: BlueZ got no Disconnect, so the display stays connected", end)
				}
			})
		}
	}
}

func TestNohupKeepsServe(t *testing.T) {
	t.Parallel()
	cmd := cliOn(t, bluezsim.Start(t, mono.config()))("serve", "-d", bluezsim.Address)
	cmd.Path, cmd.Args = "/bin/sh", append([]string{"sh", "-c", `trap "" HUP; exec "$0" "$@"`}, cmd.Args...)
	out := &lockedBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	kill := time.AfterFunc(slow*30*time.Second, func() { _ = cmd.Process.Kill() })
	defer kill.Stop()
	waitFor(t, out, "Serving")
	_ = cmd.Process.Signal(syscall.SIGHUP)
	time.Sleep(slow * 300 * time.Millisecond)
	if got := out.String(); strings.Contains(got, "stopping") {
		t.Errorf("an ignored SIGHUP stopped serve\n%s", got)
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	if err := cmd.Wait(); err != nil {
		t.Errorf("SIGTERM after an ignored SIGHUP: %v\n%s", err, out)
	}
}

func TestALostResultIsAnError(t *testing.T) {
	t.Parallel()
	direct, served := cliOn(t, bluezsim.Start(t, mono.config())), serveOnSim(t)
	for name, cmd := range map[string]*exec.Cmd{
		"help":              direct("help"),
		"help info":         direct("help", "info"),
		"info":              direct("info", "-d", bluezsim.Address),
		"volume":            served("volume"),
		"info, serve":       served("info"),
		"info -json, serve": served("info", "-json"),
	} {
		full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		cmd.Stdout, cmd.Stderr = full, &text
		_ = cmd.Run()
		_ = full.Close()
		saysWhy := strings.Count(text.String(), "error:") == 1 && strings.Contains(text.String(), "no space left")
		if code := cmd.ProcessState.ExitCode(); code != 1 || !saysWhy {
			t.Errorf("%s: exit %d, want 1 and the reason\n%s", name, code, text.String())
		}
	}
}

func TestAClosedStdoutKeepsTheLinkOfServe(t *testing.T) {
	t.Parallel()
	s, out := bluezsim.Start(t, mono.config()), &lockedBuffer{}
	cli := cliOn(t, s)
	var connects atomic.Int32
	s.Log(func(_ uint32, what string) {
		if what == "connect" {
			connects.Add(1)
		}
	})
	srv := cli("serve", "-d", bluezsim.Address)
	srv.Stderr = out
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Process.Kill(); _ = srv.Wait() }()
	waitFor(t, out, "Serving")
	for range 3 {
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		_ = pr.Close()
		cmd := cli("info")
		cmd.Stdout = pw
		_ = cmd.Run()
		_ = pw.Close()
		if code := cmd.ProcessState.ExitCode(); code != 141 {
			t.Errorf("info through serve: %v, want exit 141", cmd.ProcessState)
		}
	}
	if n := connects.Load(); n != 1 {
		t.Errorf("serve connected %d times, want 1", n)
	}
}

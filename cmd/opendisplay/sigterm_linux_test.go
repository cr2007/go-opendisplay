package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

type stopRun struct {
	cmd          *exec.Cmd
	out          *lockedBuffer
	in           io.WriteCloser
	writing      chan struct{}
	disconnected chan struct{}
	release      chan struct{}
	hold         atomic.Bool
}

// startStopRun starts the CLI with args. BlueZ holds each method in held
// until release closes. A held write also ends at a Disconnect, as in BlueZ.
func startStopRun(t *testing.T, held string, args ...string) *stopRun {
	t.Helper()
	s := bluezsim.Start(t, mono.config())
	r := &stopRun{out: &lockedBuffer{}, writing: make(chan struct{}, 64),
		disconnected: make(chan struct{}, 8), release: make(chan struct{})}
	ready := "WriteValue"
	if strings.Contains(held, "StartNotify") {
		ready = "StartNotify"
	}
	gone := make(chan struct{})
	var mu sync.Mutex
	s.Hook(func(_ uint32, method string) *dbus.Error {
		mu.Lock()
		link := gone
		if method == "Disconnect" {
			gone = make(chan struct{})
		}
		mu.Unlock()
		switch method {
		case ready:
			r.writing <- struct{}{}
		case "Disconnect":
			r.disconnected <- struct{}{}
			close(link)
		}
		if r.hold.Load() && strings.Contains(held, method) {
			if method == "WriteValue" {
				select {
				case <-r.release:
				case <-link:
				}
			} else {
				<-r.release
			}
		}
		return nil
	})
	r.hold.Store(true)
	r.cmd = cliOn(t, s)(append(args, "-d", bluezsim.Address)...)
	r.cmd.Stdout, r.cmd.Stderr = r.out, r.out
	var err error
	if r.in, err = r.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	kill := time.AfterFunc(slow*30*time.Second, func() { _ = r.cmd.Process.Signal(syscall.SIGQUIT) })
	t.Cleanup(func() { kill.Stop() })
	return r
}

// killedBy reports whether cmd ended by sig.
func killedBy(cmd *exec.Cmd, sig syscall.Signal) bool {
	ws, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
	return ws.Signaled() && ws.Signal() == sig
}

// await waits for c, or for text in the output when c is nil.
func (r *stopRun) await(t *testing.T, c chan struct{}, text string) {
	t.Helper()
	deadline := time.After(slow * 10 * time.Second)
	for c != nil || !strings.Contains(r.out.String(), text) {
		select {
		case <-c:
			return
		case <-deadline:
			t.Fatalf("no %q\n%s", text, r.out.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestAStopEndsAWaitForAFile(t *testing.T) {
	t.Parallel()
	img, dir := stripes(t, mono, "a.png"), t.TempDir()
	for name, args := range map[string][]string{
		"stdin":   {"upload", "-d", bluezsim.Address, "-"},
		"image":   {"upload", "-d", bluezsim.Address, filepath.Join(dir, "image")},
		"preview": {"upload", "-d", bluezsim.Address, "-dry-run", "-preview", filepath.Join(dir, "preview"), img},
		"key":     {"info", "-d", bluezsim.Address, "-key-file", filepath.Join(dir, "key")},
		"config":  {"write-config", "-d", bluezsim.Address, "-y", filepath.Join(dir, "config")},
	} {
		if name != "stdin" {
			if err := syscall.Mkfifo(filepath.Join(dir, name), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := cliOn(t, bluezsim.Start(t, mono.config()))(args...)
			if _, err := cmd.StdinPipe(); err != nil {
				t.Fatal(err)
			}
			end := begin(t, cmd)
			time.Sleep(slow * time.Second)
			start := time.Now()
			_ = cmd.Process.Signal(os.Interrupt)
			if code, out := end(); code != 130 || time.Since(start) > slow*5*time.Second {
				t.Errorf("exit %d %v after Ctrl-C, want 130 in 5 s\n%s", code, time.Since(start), out)
			}
		})
	}
}

func TestSIGTERMClosesTheLink(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, command, held, input, ready, then string
	}{
		{name: "one-shot", command: "buzz", held: "WriteValue"},
		{name: "serve", command: "serve", ready: "Serving"},
		{name: "serve while it connects", command: "serve", held: "StartNotify"},
		{name: "serve while it reads the config", command: "serve", held: "WriteValue"},
		{name: "shell while it reads the config", command: "shell", held: "WriteValue"},
		{name: "idle shell", command: "shell", input: "help\n", ready: "Commands:"},
		{name: "shell command", command: "shell", held: "WriteValue", input: "help\n", ready: "Commands:", then: "buzz\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := startStopRun(t, c.held, c.command)
			defer close(r.release)
			r.hold.Store(c.then == "")
			_, _ = io.WriteString(r.in, c.input)
			if c.ready == "" {
				r.await(t, r.writing, "write")
			} else {
				r.await(t, nil, c.ready)
			}
			if c.then != "" {
				for len(r.writing) > 0 {
					<-r.writing
				}
				r.hold.Store(true)
				_, _ = io.WriteString(r.in, c.then)
				r.await(t, r.writing, "write")
			}
			start := time.Now()
			_ = r.cmd.Process.Signal(syscall.SIGTERM)
			_ = r.cmd.Wait()
			took, got := time.Since(start), r.out.String()
			want, asWanted := "the end by SIGTERM", killedBy(r.cmd, syscall.SIGTERM)
			if c.command == "serve" {
				want, asWanted = "exit 0", r.cmd.ProcessState.ExitCode() == 0
			}
			wrongEnd := !asWanted || took > slow*15*time.Second
			if wrongEnd {
				t.Errorf("%v after %v, want %s\n%s", r.cmd.ProcessState, took, want, got)
			}
			if len(r.disconnected) == 0 {
				t.Errorf("BlueZ got no Disconnect\n%s", got)
			}
			if strings.Contains(got, "Ctrl-C again") {
				t.Errorf("SIGTERM printed the Ctrl-C stop line\n%s", got)
			}
		})
	}
}

func TestSIGTERMEndsAShellAfterCtrlC(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	disconnects := make(chan struct{}, 8)
	s.Log(func(_ uint32, what string) {
		if what == "disconnect" {
			disconnects <- struct{}{}
		}
	})
	term := shellOnTerminal(t, s)
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		_ = syscall.Kill(term.Pid(), sig)
		time.Sleep(slow * 200 * time.Millisecond)
	}
	if _, err := term.WaitExit(slow * 20 * time.Second); err != nil {
		t.Fatal(err)
	}
	if end, _ := term.ExitStatus(); end.Signal != syscall.SIGTERM || len(disconnects) == 0 {
		t.Errorf("%v and %d disconnects, want the end by SIGTERM and a disconnect\n%s", end, len(disconnects), term.Screen().Text())
	}
}

func TestSIGTERMSaysStopping(t *testing.T) {
	t.Parallel()
	const line = "stopping (send SIGTERM again to quit at once)\n"
	r := startStopRun(t, "StartNotify Disconnect", "buzz")
	defer close(r.release)
	r.await(t, r.writing, "StartNotify")
	_ = r.cmd.Process.Signal(syscall.SIGTERM)
	r.await(t, nil, line)
	_ = r.cmd.Wait()
	got := r.out.String()
	inOrder := strings.Count(got, line) == 1 && strings.Index(got, line) < strings.Index(got, "terminated\n")
	if !inOrder || !killedBy(r.cmd, syscall.SIGTERM) {
		t.Errorf("%v\n%s\nwant %q once, then \"terminated\" and the end by SIGTERM", r.cmd.ProcessState, got, line)
	}
}

func TestSecondSignalAfterSIGTERMQuitsAtOnce(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"buzz", "serve", "shell"} {
		for _, second := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
			t.Run(command+" "+second.String(), func(t *testing.T) {
				t.Parallel()
				held, input := "Disconnect", ""
				switch command {
				case "buzz":
					held = "StartNotify Disconnect"
				case "shell":
					input = "help\n"
				}
				r := startStopRun(t, held, command)
				defer close(r.release)
				_, _ = io.WriteString(r.in, input)
				switch command {
				case "buzz":
					r.await(t, r.writing, "StartNotify")
				case "serve":
					r.await(t, nil, "Serving")
				default:
					r.await(t, nil, "Commands:")
				}
				_ = r.cmd.Process.Signal(syscall.SIGTERM)
				r.await(t, r.disconnected, "Disconnect")
				start := time.Now()
				_ = r.cmd.Process.Signal(second)
				_ = r.cmd.Wait()
				took := time.Since(start)
				killedAtOnce := killedBy(r.cmd, second) && took < slow*time.Second
				if !killedAtOnce {
					t.Errorf("%v after %v, want the end by %v at once\n%s", r.cmd.ProcessState, took, second, r.out.String())
				}
			})
		}
	}
}

func TestCtrlCStopsAReconnect(t *testing.T) {
	t.Parallel()
	r := startStopRun(t, "WriteValue", "shell")
	defer close(r.release)
	r.hold.Store(false)
	_, _ = io.WriteString(r.in, "reboot\n")
	r.await(t, nil, "Reboot sent.")
	for len(r.writing) > 0 {
		<-r.writing
	}
	r.hold.Store(true)
	_, _ = io.WriteString(r.in, "buzz\n")
	r.await(t, r.writing, "write")
	for len(r.disconnected) > 0 {
		<-r.disconnected
	}
	start := time.Now()
	_ = r.cmd.Process.Signal(os.Interrupt)
	_ = r.cmd.Wait()
	stopped := r.cmd.ProcessState.ExitCode() == 130 && time.Since(start) < slow*15*time.Second
	if !stopped || len(r.disconnected) == 0 {
		t.Errorf("%v after %v, want exit 130 and a Disconnect\n%s", r.cmd.ProcessState, time.Since(start), r.out.String())
	}
}

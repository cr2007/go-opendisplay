package main

import (
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
	"github.com/godbus/dbus/v5"

	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

func TestShellOnATerminalEndsAtTheSecondSIGTERM(t *testing.T) {
	t.Parallel()
	for _, ctrlC := range []bool{false, true} {
		t.Run(fmt.Sprintf("Ctrl-C before it: %v", ctrlC), func(t *testing.T) {
			t.Parallel()
			s := bluezsim.Start(t, mono.config())
			closing, release := make(chan bool, 8), make(chan bool)
			defer close(release)
			s.Hook(func(_ uint32, method string) *dbus.Error {
				if method == "Disconnect" {
					closing <- true
					<-release
				}
				return nil
			})
			cmd := cliOn(t, s)("shell", "-d", bluezsim.Address)
			term := tuitest.StartT(t, cmd.Args, tuitest.WithSize(120, 20), tuitest.WithEnv(cmd.Env...))
			prompts := 1
			if err := term.WaitForText("Fake>", slow*10*time.Second); err != nil {
				t.Fatal(err)
			}
			if ctrlC {
				prompts = 2
				_ = syscall.Kill(term.Pid(), syscall.SIGINT)
			}
			shown := func(s tuitest.Screen) bool { return strings.Count(s.Text(), "Fake>") == prompts }
			if err := term.WaitFor(shown, slow*10*time.Second); err != nil {
				t.Fatal(err)
			}
			_ = syscall.Kill(term.Pid(), syscall.SIGTERM)
			select {
			case <-closing:
			case <-time.After(slow * 10 * time.Second):
				t.Fatalf("no Disconnect after the first SIGTERM\n%s", term.Screen().Text())
			}
			start := time.Now()
			_ = syscall.Kill(term.Pid(), syscall.SIGTERM)
			if _, err := term.WaitExit(slow * 10 * time.Second); err != nil || time.Since(start) > slow*time.Second {
				t.Errorf("end after %v, %v; want at once\n%s", time.Since(start), err, term.Screen().Text())
			}
		})
	}
}

package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

func TestBlueZFaultsGiveAClearError(t *testing.T) {
	refuse := func(name, text string) func() *dbus.Error {
		return func() *dbus.Error { return dbus.NewError(name, []any{text}) }
	}
	for _, c := range []struct {
		name, method string
		do           func() *dbus.Error
		want, hint   string
	}{
		{"off", "StartDiscovery", refuse("org.bluez.Error.NotReady", "Resource Not Ready"), "error: cannot use Bluetooth: scan: Resource Not Ready", bluetoothHint},
		{"abort", "Connect", refuse("org.bluez.Error.Failed", "le-connection-abort-by-local"), "error: cannot use Bluetooth: connect ", bluetoothHint},
		{"gone", "Connect", refuse("org.freedesktop.DBus.Error.UnknownObject", "no such object"), "error: cannot use Bluetooth: connect ", bluetoothHint},
		{"notify", "StartNotify", refuse("org.bluez.Error.NotPermitted", "Notify acquired"), "error: cannot use Bluetooth: subscribe to the display: Notify acquired", bluetoothHint},
		{"write", "WriteValue", refuse("org.bluez.Error.Failed", "Not connected"), "error: write to the display: Not connected", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := bluezsim.Start(t, mono.config())
			s.Hook(func(_ uint32, method string) *dbus.Error {
				if method == c.method {
					return c.do()
				}
				return nil
			})
			code, out := output(t, cliOn(t, s)("buzz", "-d", bluezsim.Address))
			if code != 1 || !strings.HasPrefix(out, c.want) || !strings.Contains(out, c.hint) {
				t.Errorf("exit %d\n%s\nwant exit 1, %q and the hint %q", code, out, c.want, c.hint)
			}
		})
	}
}

func TestFileFaultsGiveAClearError(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	cli, dir := cliOn(t, s), t.TempDir()
	png := stripes(t, mono, "a.png")
	stdin := cli("upload", "-d", bluezsim.Address, "-")
	stdin.Stdin = strings.NewReader("not an image")
	for _, c := range []struct {
		cmd  *exec.Cmd
		want string
	}{
		{cli("upload", "-d", bluezsim.Address, "-state", dir, png), "is a directory"},
		{cli("upload", "-d", bluezsim.Address, "-state", dir+"/none/state", png), "no such file or directory"},
		{stdin, "stdin"},
	} {
		if code, out := output(t, c.cmd); code != 1 || !strings.Contains(out, c.want) {
			t.Errorf("%v: exit %d, want 1 and %q\n%s", c.cmd.Args[1:], code, c.want, out)
		}
	}
	if n := len(s.Display.Uploads()); n != 0 {
		t.Errorf("%d uploads after file errors, want 0", n)
	}
}

func TestCtrlCStopsAScan(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	scans := make(chan struct{}, 8)
	s.Log(func(_ uint32, what string) {
		if what == "scan" {
			scans <- struct{}{}
		}
	})
	cmd := cliOn(t, s)("info", "-d", "nobody")
	end := begin(t, cmd)
	<-scans
	start := time.Now()
	_ = cmd.Process.Signal(os.Interrupt)
	if code, out := end(); code != 130 || time.Since(start) > slow*5*time.Second {
		t.Errorf("exit %d %v after Ctrl-C, want 130 at once\n%s", code, time.Since(start), out)
	}
}

func TestCtrlCStopsAHangingConnect(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"buzz", "-d", bluezsim.Address}, {"serve", "-d", bluezsim.Address}} {
		s := bluezsim.Start(t, mono.config())
		connecting, release := make(chan struct{}), make(chan struct{})
		s.Hook(func(_ uint32, method string) *dbus.Error {
			if method == "Connect" {
				close(connecting)
				<-release
			}
			return nil
		})
		cmd := cliOn(t, s)(args...)
		end := begin(t, cmd)
		select {
		case <-connecting:
		case <-time.After(slow * 10 * time.Second):
			t.Error("no connect")
		}
		stopped := time.Now()
		_ = cmd.Process.Signal(os.Interrupt)
		code, out := end()
		close(release)
		if d := time.Since(stopped); code != 130 || d > slow*8*time.Second {
			t.Errorf("%s: exit %d %v after Ctrl-C, want 130 at once\n%s", args[0], code, d, out)
		}
	}
}

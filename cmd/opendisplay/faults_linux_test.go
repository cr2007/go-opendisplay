package main

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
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
			wrongFailure := code != 1 || !strings.HasPrefix(out, c.want) || !strings.Contains(out, c.hint)
			if wrongFailure {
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
	for _, c := range []struct{ command, held string }{{"buzz", "Connect"}, {"serve", "Connect"}, {"buzz", "StartNotify"}} {
		// Step 1: Hold the BlueZ call and the Disconnect.
		s := bluezsim.Start(t, mono.config())
		connecting, release := make(chan struct{}), make(chan struct{})
		var cancelled atomic.Bool
		s.Hook(func(_ uint32, method string) *dbus.Error {
			if method == c.held {
				close(connecting)
				<-release
			}
			if method == "Disconnect" {
				cancelled.Store(true)
				<-release
			}
			return nil
		})
		cmd := cliOn(t, s)(c.command, "-d", bluezsim.Address)
		end := begin(t, cmd)
		select {
		case <-connecting:
		case <-time.After(slow * 10 * time.Second):
			t.Errorf("no %s", c.held)
		}
		// Step 2: Send Ctrl-C; the command must end and stop the connect.
		stopped := time.Now()
		_ = cmd.Process.Signal(os.Interrupt)
		code, out := end()
		close(release)
		if d := time.Since(stopped); code != 130 || d > slow*8*time.Second {
			t.Errorf("%s, held %s: exit %d %v after Ctrl-C, want 130 at once\n%s", c.command, c.held, code, d, out)
		}
		if !cancelled.Load() {
			t.Errorf("%s, held %s: BlueZ got no request to stop the connect", c.command, c.held)
		}
	}
}

func TestHeldDisconnectEndsAOneShotCommand(t *testing.T) {
	t.Parallel()
	// Step 1: Hold each Disconnect until the command ends.
	s := bluezsim.Start(t, mono.config())
	release := make(chan struct{})
	var asked atomic.Bool
	s.Hook(func(_ uint32, method string) *dbus.Error {
		if method == "Disconnect" {
			asked.Store(true)
			<-release
		}
		return nil
	})
	// Step 2: The command does its work, asks BlueZ to disconnect, and ends.
	start := time.Now()
	code, out := output(t, cliOn(t, s)("buzz", "-d", bluezsim.Address))
	close(release)
	if d := time.Since(start); code != 0 || d > slow*10*time.Second {
		t.Errorf("exit %d after %v, want 0 within the disconnect grace\n%s", code, d, out)
	}
	if !asked.Load() {
		t.Error("BlueZ got no Disconnect")
	}
}

func TestOpenKeyedFailsWithNoKnownKeyFile(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	cmd := cliOn(t, s)("unclaim", "-y", "-d", bluezsim.Address)
	cmd.Env = append(cmd.Env, "HOME=")
	if code, out := output(t, cmd); code != 1 || !strings.Contains(out, "no key file") {
		t.Fatalf("exit %d\n%s\nwant exit 1 and \"no key file\"", code, out)
	}
}

func TestShellConnectsAgainAfterADropAndARestart(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	events := make(chan string, 64)
	s.Log(func(_ uint32, what string) { events <- what })
	count := map[string]int{}
	await := func(what string) {
		for {
			select {
			case e := <-events:
				if count[e]++; e == what {
					return
				}
			case <-time.After(slow * 20 * time.Second):
				t.Fatalf("no %q: %v", what, count)
			}
		}
	}
	// Step 1: Buzz in a shell, then drop the link on the BlueZ side.
	cmd := cliOn(t, s)("shell", "-d", bluezsim.Address)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	end := begin(t, cmd)
	_, _ = io.WriteString(in, "buzz\n")
	await("notify")
	time.Sleep(slow * 500 * time.Millisecond)
	bus, err := dbus.Connect(s.Bus)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	if err := bus.Object("org.bluez", dbus.ObjectPath("/org/bluez/hci0/dev_"+strings.ReplaceAll(bluezsim.Address, ":", "_"))).Call("org.bluez.Device1.Disconnect", 0).Err; err != nil {
		t.Fatal(err)
	}
	time.Sleep(slow * 500 * time.Millisecond)
	// Step 2: Buzz, restart the display and buzz again; each needs a new link at most once.
	_, _ = io.WriteString(in, "buzz\nreboot\nbuzz\nexit\n")
	code, out := end()
	for len(events) > 0 {
		count[<-events]++
	}
	noRecovery := code != 0 || count["connect"] != 3 || strings.Count(out, "Link lost") != 1 || strings.Count(out, "Buzzer 0 plays") != 3
	if noRecovery {
		t.Fatalf("exit %d, %d connects, want 3 connects, 1 lost link and 3 buzzes\n%s", code, count["connect"], out)
	}
}

func TestScanTimeForANameAndForTheOnlyDisplay(t *testing.T) {
	if testing.Short() {
		t.Skip("scans for 20 s")
	}
	t.Parallel()
	for _, c := range []struct {
		args []string
		wait time.Duration
	}{{[]string{"info", "-d", "nobody"}, 20 * time.Second}, {[]string{"info"}, 5 * time.Second}} {
		t.Run(c.wait.String(), func(t *testing.T) {
			t.Parallel()
			cmd := cliOn(t, bluezsim.Start(t, mono.config()))(c.args...)
			start := time.Now()
			_, out := output(t, cmd)
			if d := time.Since(start); d < c.wait || d > c.wait+slow*8*time.Second {
				t.Errorf("%v took %v, want about %v\n%s", c.args, d, c.wait, out)
			}
		})
	}
}

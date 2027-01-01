package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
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
		{"off", "StartDiscovery", refuse("org.bluez.Error.NotReady", "Resource Not Ready"), "error: cannot use Bluetooth: scan: Resource Not Ready", `"bluetoothctl power on"`},
		{"abort", "Connect", refuse("org.bluez.Error.Failed", "le-connection-abort-by-local"), "error: cannot use Bluetooth: connect ", "move closer"},
		{"gone", "Connect", refuse("org.freedesktop.DBus.Error.UnknownObject", "no such object"), "error: cannot use Bluetooth: connect ", "switch Bluetooth off and on"},
		{"notify", "StartNotify", refuse("org.bluez.Error.NotPermitted", "Notify acquired"), "error: cannot use Bluetooth: subscribe to the display: Notify acquired", "switch Bluetooth off and on"},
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

func TestScanFaultGetsAHint(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	s.Hook(func(_ uint32, method string) *dbus.Error {
		if method == "StartDiscovery" {
			return dbus.NewError("org.bluez.Error.InProgress", []any{"Operation already in progress"})
		}
		return nil
	})
	code, out := output(t, cliOn(t, s)("scan", "-t", fmt.Sprint(3*slow, "s")))
	noHint := code != 1 || !strings.Contains(out, "error: cannot use Bluetooth: scan: ") || !strings.Contains(out, "hint: close other Bluetooth programs")
	if noHint {
		t.Errorf("exit %d\n%s\nwant exit 1 and the hint for a busy adapter", code, out)
	}
}

func TestScanKeepsItsDisplaysWhenBlueZStopsIt(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	held := make(chan struct{})
	t.Cleanup(func() { close(held) })
	var starts atomic.Int32
	s.Hook(func(_ uint32, method string) *dbus.Error {
		if method != "StartDiscovery" {
			return nil
		}
		if starts.Add(1) > 1 {
			<-held
		}
		time.AfterFunc(slow*500*time.Millisecond, s.StopScan)
		return nil
	})
	code, out := output(t, cliOn(t, s)("scan", "-t", fmt.Sprint(3*slow, "s")))
	displayLost := code != 0 || !strings.Contains(out, bluezsim.Address) || starts.Load() < 2
	if displayLost {
		t.Errorf("exit %d after %d starts\n%s\nwant exit 0 and the display of the first try", code, starts.Load(), out)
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
		{cli("upload", "-d", bluezsim.Address, "-state", dir+"/none/state", png), "none/state: no such file or directory"},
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
		t.Run(c.command+", held "+c.held, func(t *testing.T) {
			t.Parallel()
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
				t.Errorf("exit %d %v after Ctrl-C, want 130 at once\n%s", code, d, out)
			}
			if !cancelled.Load() {
				t.Error("BlueZ got no request to stop the connect")
			}
		})
	}
}

func TestCtrlCSaysStoppingAtOnce(t *testing.T) {
	t.Parallel()
	const line = "stopping (press Ctrl-C again to quit at once)"
	for _, twice := range []bool{false, true} {
		// Step 1: Hold StartNotify and the Disconnect, so the stop waits the whole grace.
		s := bluezsim.Start(t, mono.config())
		notifying, release := make(chan struct{}), make(chan struct{})
		s.Hook(func(_ uint32, method string) *dbus.Error {
			switch method {
			case "StartNotify":
				close(notifying)
				<-release
			case "Disconnect":
				<-release
			}
			return nil
		})
		cmd, out := cliOn(t, s)("buzz", "-d", bluezsim.Address), &lockedBuffer{}
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		kill := time.AfterFunc(slow*30*time.Second, func() { _ = cmd.Process.Signal(syscall.SIGQUIT) })
		select {
		case <-notifying:
		case <-time.After(slow * 10 * time.Second):
			t.Error("no StartNotify")
		}
		// Step 2: Ctrl-C prints the line at once, while the stop goes on.
		_ = cmd.Process.Signal(os.Interrupt)
		said := false
		for deadline := time.Now().Add(slow * time.Second); !said && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			said = strings.Contains(out.String(), line)
		}
		if !said {
			t.Errorf("twice %v: no %q within %v of Ctrl-C\n%s", twice, line, slow*time.Second, out)
		}
		// Step 3: A second Ctrl-C quits at once. With one, the stop ends with exit 130.
		second := time.Now()
		if twice {
			_ = cmd.Process.Signal(os.Interrupt)
		}
		_ = cmd.Wait()
		took := time.Since(second)
		kill.Stop()
		close(release)
		ws, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
		killedBySIGINT := ws.Signaled() && ws.Signal() == syscall.SIGINT
		got := out.String()
		saidOnceFirst := strings.Count(got, line) == 1 && (twice || strings.Index(got, line) < strings.Index(got, "interrupted"))
		secondQuitLate := twice && (!killedBySIGINT || took > slow*time.Second)
		switch {
		case secondQuitLate:
			t.Errorf("second Ctrl-C: %v after %v, want the end by SIGINT at once\n%s", cmd.ProcessState, took, got)
		case !twice && cmd.ProcessState.ExitCode() != 130:
			t.Errorf("one Ctrl-C: %v, want exit 130 after the stop\n%s", cmd.ProcessState, got)
		case !saidOnceFirst:
			t.Errorf("twice %v: want %q once, before \"interrupted\"\n%s", twice, line, got)
		}
	}
}

func TestShellCtrlCSaysNoStopping(t *testing.T) {
	t.Parallel()
	// Step 1: Press Ctrl-C at the prompt of a shell on a terminal.
	term := shellOnTerminal(t, bluezsim.Start(t, mono.config()))
	if err := syscall.Kill(term.Pid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	time.Sleep(slow * 200 * time.Millisecond)
	// Step 2: The shell goes on, so it says nothing about a stop, and ends at exit.
	if err := term.SendKeys("exit", tuitest.Enter); err != nil {
		t.Fatal(err)
	}
	code, err := term.WaitExit(slow * 20 * time.Second)
	got := term.Screen().Text()
	quietExit := err == nil && code == 0 && !strings.Contains(got, "stopping")
	if !quietExit {
		t.Errorf("exit %d, %v\n%s\nwant exit 0 and no stop line", code, err, got)
	}
}

// shellOnTerminal starts the shell on a terminal and waits until its loop ran one command.
func shellOnTerminal(t *testing.T, s *bluezsim.Sim) *tuitest.Terminal {
	t.Helper()
	cmd := cliOn(t, s)("shell", "-d", bluezsim.Address)
	term := tuitest.StartT(t, cmd.Args, tuitest.WithSize(100, 40), tuitest.WithEnv(cmd.Env...))
	for _, step := range []struct{ want, keys string }{{bluezsim.Name + ">", "help"}, {"End the shell", ""}} {
		if err := term.WaitForText(step.want, slow*20*time.Second); err != nil {
			t.Fatalf("%v\n%s", err, term.Screen().Text())
		}
		if err := term.SendKeys(step.keys, tuitest.Enter); err != nil {
			t.Fatal(err)
		}
	}
	return term
}

func TestAPipedShellEndsAtCtrlC(t *testing.T) {
	t.Parallel()
	for _, then := range []string{"", "buzz\n"} {
		// Step 1: Press Ctrl-C between two lines.
		cmd, out := cliOn(t, bluezsim.Start(t, mono.config()))("shell", "-d", bluezsim.Address), &lockedBuffer{}
		cmd.Stdout, cmd.Stderr = out, out
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		kill := time.AfterFunc(slow*30*time.Second, func() { _ = cmd.Process.Kill() })
		defer kill.Stop()
		_, _ = io.WriteString(in, "help\n")
		waitFor(t, out, "End the shell")
		_ = cmd.Process.Signal(os.Interrupt)
		waitFor(t, out, "stopping (press Ctrl-C again to quit at once)")
		// Step 2: The next line does not run, and the end of the input does not hide the stop.
		_, _ = io.WriteString(in, then)
		_ = in.Close()
		_ = cmd.Wait()
		got := out.String()
		stopped := cmd.ProcessState.ExitCode() == 130 && strings.HasSuffix(got, "\ninterrupted\n")
		if !stopped || strings.Contains(got, "Buzzer 0 plays") {
			t.Errorf("then %q: %v, want exit 130 and no buzz\n%s", then, cmd.ProcessState, got)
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

func TestCtrlCStopsTheMelody(t *testing.T) {
	melody := strings.TrimSpace(strings.Repeat("A5:1000 ", 60))
	for _, c := range []struct {
		name  string
		inACK bool
	}{{"during the ACK of a frame", true}, {"between two frames", false}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := bluezsim.Start(t, mono.config())
			var writes, atClose atomic.Int32
			// Step 1: Write 1 reads the config and write 2 is the first melody frame. Send Ctrl-C at it.
			s.Hook(func(who uint32, method string) *dbus.Error {
				switch method {
				case "WriteValue":
					if writes.Add(1) != 2 {
						return nil
					}
					stop := func() { _ = syscall.Kill(int(who), syscall.SIGINT) }
					if !c.inACK {
						time.AfterFunc(slow*300*time.Millisecond, stop)
						return nil
					}
					stop()
					time.Sleep(slow * 200 * time.Millisecond)
				case "Disconnect":
					// Step 2: BlueZ keeps the link for 2 s after Disconnect (ADR 8 item 9).
					atClose.CompareAndSwap(0, writes.Load())
					time.Sleep(2 * time.Second)
				}
				return nil
			})
			code, out := output(t, cliOn(t, s)("buzz", "-d", bluezsim.Address, "-melody", melody))
			if code != 130 || atClose.Load() != 3 {
				t.Errorf("exit %d, %d writes before the Disconnect, %d in all; want 130 and 3: the config read, the melody, the stop frame\n%s",
					code, atClose.Load(), writes.Load(), out)
			}
		})
	}
}

func TestAStopEndsTheMelodyOfANewLink(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		s := bluezsim.Start(t, mono.config())
		var writes, atClose atomic.Int32
		// Step 1: The config read, reboot, a new link with a config read, then the melody. Stop there.
		s.Hook(func(who uint32, method string) *dbus.Error {
			switch {
			case method == "WriteValue" && writes.Add(1) == 4:
				_ = syscall.Kill(int(who), sig)
				time.Sleep(slow * 200 * time.Millisecond)
			case method == "Disconnect" && writes.Load() >= 4:
				atClose.CompareAndSwap(0, writes.Load())
			}
			return nil
		})
		cmd := cliOn(t, s)("shell", "-d", bluezsim.Address)
		cmd.Stdin = strings.NewReader("reboot\nbuzz -melody \"" + strings.TrimSpace(strings.Repeat("A5:1000 ", 60)) + "\"\n")
		if _, out := output(t, cmd); atClose.Load() != 5 {
			t.Errorf("%v: %d writes before the Disconnect, want 5: the stop frame follows the melody\n%s", sig, atClose.Load(), out)
		}
	}
}

func TestPreviewToAClosedPipeExitsLikeStdout(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	closeReader(r)
	cmd := cliOn(t, s)("upload", "-d", bluezsim.Address, "-dry-run", "-preview", "/dev/stdout", stripes(t, mono, "a.png"))
	var e strings.Builder
	cmd.Stdout, cmd.Stderr = w, &e
	_ = cmd.Run()
	_ = w.Close()
	if code := cmd.ProcessState.ExitCode(); code != 141 || strings.Contains(e.String(), "error") {
		t.Errorf("exit %d, stderr %q; want 141 and no error", code, e.String())
	}
}

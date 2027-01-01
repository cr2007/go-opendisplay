package main

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
	"github.com/godbus/dbus/v5"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

func TestPreviewConnectsAgainOnBlueZ(t *testing.T) {
	t.Parallel()
	// Step 1: Start the preview while Bluetooth is off.
	s := bluezsim.Start(t, mono.config())
	var on atomic.Bool
	s.Hook(func(_ uint32, method string) *dbus.Error {
		if method == "StartDiscovery" && !on.Load() {
			return dbus.NewError("org.bluez.Error.NotReady", []any{"Resource Not Ready"})
		}
		return nil
	})
	cmd := cliOn(t, s)("preview", "-image", "blocks", "-no-motion", "-d", bluezsim.Address, stripes(t, mono, "s.png"))
	term := tuitest.StartT(t, cmd.Args, tuitest.WithSize(120, 36), tuitest.WithEnv(cmd.Env...))
	if err := term.WaitForText("s connect", slow*20*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, term.Screen().Text())
	}
	// Step 2: Switch Bluetooth on and press s.
	on.Store(true)
	if err := term.SendKeys("s"); err != nil {
		t.Fatal(err)
	}
	err := term.WaitForStable(func(s tuitest.Screen) bool {
		return strings.Contains(s.Text(), "to  "+bluezsim.Name) && !strings.Contains(s.Text(), "waiting for the display")
	}, slow*20*time.Second)
	if err != nil {
		t.Fatalf("%v\n%s", err, term.Screen().Text())
	}
	// Step 3: Send the image and quit.
	if err := term.SendKeys("s"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("Full refresh in", slow*20*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, term.Screen().Text())
	}
	if !strings.Contains(term.Screen().Text(), "s send") {
		t.Errorf("no send key after the connect:\n%s", term.Screen().Text())
	}
	quit(t, term)
}

// previewOnBlueZ starts preview on s and waits until the image shows.
func previewOnBlueZ(t *testing.T, s *bluezsim.Sim) *tuitest.Terminal {
	t.Helper()
	cmd := cliOn(t, s)("preview", "-image", "blocks", "-no-motion", "-d", bluezsim.Address, stripes(t, mono, "s.png"))
	term := tuitest.StartT(t, cmd.Args, tuitest.WithSize(120, 36), tuitest.WithEnv(cmd.Env...))
	err := term.WaitForStable(func(s tuitest.Screen) bool {
		txt := s.Text()
		return strings.Contains(txt, "to  "+bluezsim.Name) && !strings.Contains(txt, "waiting for the display") && !strings.Contains(txt, "dithering")
	}, slow*20*time.Second)
	if err != nil {
		t.Fatalf("%v\n%s", err, term.Screen().Text())
	}
	return term
}

// holdCall makes s hold call number n of method, until free runs or the test ends. held closes at that call.
func holdCall(t *testing.T, s *bluezsim.Sim, method string, n int32) (held <-chan struct{}, free func()) {
	t.Helper()
	var calls atomic.Int32
	asked, release := make(chan struct{}), make(chan struct{})
	free = sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)
	s.Hook(func(_ uint32, m string) *dbus.Error {
		if m == method && calls.Add(1) == n {
			close(asked)
			<-release
		}
		return nil
	})
	return asked, free
}

// pressAt sends key, waits until BlueZ holds a call, and sends q.
func pressAt(t *testing.T, term *tuitest.Terminal, key any, held <-chan struct{}) {
	t.Helper()
	if err := term.SendKeys(key); err != nil {
		t.Fatal(err)
	}
	select {
	case <-held:
	case <-time.After(slow * 20 * time.Second):
		t.Fatalf("BlueZ got no call to hold\n%s", term.Screen().Text())
	}
	if err := term.SendKeys("q"); err != nil {
		t.Fatal(err)
	}
}

func ended(t *testing.T, term *tuitest.Terminal) {
	t.Helper()
	if code, err := term.WaitExit(slow * 20 * time.Second); err != nil || code != 0 {
		t.Fatalf("exit %d, %v; want 0\n%s", code, err, term.Snapshot())
	}
}

func TestPreviewQuitDuringAReconnectClosesTheLink(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ key, step string }{
		{"s", "Connect"}, {"s", "StartNotify"}, {"s", "WriteValue"}, {"b", "StartNotify"},
	} {
		t.Run(c.key+" "+c.step, func(t *testing.T) {
			t.Parallel()
			// Step 1: Drop the link, and count the open links from here.
			s := bluezsim.Start(t, mono.config())
			term := previewOnBlueZ(t, s)
			var linked atomic.Bool
			s.Log(func(_ uint32, event string) {
				switch event {
				case "connect":
					linked.Store(true)
				case "disconnect":
					linked.Store(false)
				}
			})
			s.Remove()
			if err := term.WaitForText("link dropped", slow*10*time.Second); err != nil {
				t.Fatal(err)
			}
			// Step 2: Quit while a send or a beep connects again.
			held, _ := holdCall(t, s, c.step, 1)
			pressAt(t, term, c.key, held)
			ended(t, term)
			if linked.Load() {
				t.Error("the program ended with no Disconnect: the display stays connected")
			}
		})
	}
}

// sendWrites gives the number of GATT writes of one full send on a new display.
func sendWrites(t *testing.T) int32 {
	t.Helper()
	s := bluezsim.Start(t, small.config())
	term := previewOnBlueZ(t, s)
	var writes atomic.Int32
	s.Hook(func(_ uint32, method string) *dbus.Error {
		if method == "WriteValue" {
			writes.Add(1)
		}
		return nil
	})
	if err := term.SendKeys("s"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("Full refresh in", slow*20*time.Second); err != nil {
		t.Fatal(err)
	}
	quit(t, term)
	return writes.Load()
}

func TestPreviewQuitNoteMatchesTheDisplay(t *testing.T) {
	t.Parallel()
	last := sendWrites(t)
	for _, c := range []struct {
		name  string
		write int32
		delay time.Duration
	}{
		{"half of the data", last / 2, 0},
		{"the frame before the last one", last - 1, 0},
		{"the frame before the last one, late", last - 1, 20 * time.Millisecond},
		{"the last frame", last, 0},
		{"the last frame, late", last, 20 * time.Millisecond},
		{"the last frame, after the end", last, time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// Step 1: Quit while BlueZ holds a write, and let it go after the delay.
			s := bluezsim.Start(t, small.config())
			term := previewOnBlueZ(t, s)
			held, free := holdCall(t, s, "WriteValue", c.write)
			pressAt(t, term, "s", held)
			time.AfterFunc(c.delay, free)
			ended(t, term)
			free()
			time.Sleep(100 * time.Millisecond)
			// Step 2: Compare the line after the quit with the display.
			ups, text := s.Display.Uploads(), term.Screen().Text()
			shown := len(ups) > 0 && ups[len(ups)-1].Shown
			switch {
			case strings.Contains(text, "keeps its old image"):
				if shown {
					t.Error("the display shows the new image, and the line says that it keeps the old one")
				}
			case strings.Contains(text, "shows the new image."):
				if !shown {
					t.Error("the display keeps its old image, and the line says that it shows the new one")
				}
			case !shown && !strings.Contains(text, "Result not known"):
				t.Errorf("no word on a send that did not end:\n%s", text)
			}
		})
	}
}

func TestPreviewQuitDuringAVolumeWriteSaysSo(t *testing.T) {
	t.Parallel()
	// Step 1: Quit while BlueZ holds the config write.
	s := bluezsim.Start(t, mono.config())
	term := previewOnBlueZ(t, s)
	if err := term.SendKeys(tuitest.Up, tuitest.Left); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("enter set volume", slow*10*time.Second); err != nil {
		t.Fatal(err)
	}
	held, free := holdCall(t, s, "WriteValue", 1)
	pressAt(t, term, tuitest.Enter, held)
	ended(t, term)
	// Step 2: The line gives the command that finishes the change.
	if text := term.Screen().Text(); !strings.Contains(text, `run "opendisplay volume -set 49"`) {
		t.Errorf("no word on the volume after the quit:\n%s", text)
	}
	free()
	if code, out := output(t, cliOn(t, s)("volume", "-set", "49", "-d", bluezsim.Address)); code != 0 {
		t.Fatalf("the command of the line: exit code %d, %s", code, out)
	}
	if _, out := output(t, cliOn(t, s)("volume", "-d", bluezsim.Address)); !strings.Contains(out, "49%") {
		t.Errorf("the display has %q, want 49%%", out)
	}
}

func TestPreviewReadsTheConfigAgainAfterAReconnect(t *testing.T) {
	t.Parallel()
	// Step 1: Drop the link, and change the panel and the volume from another client.
	s := bluezsim.Start(t, mono.config())
	term := previewOnBlueZ(t, s)
	s.Remove()
	if err := term.WaitForText("link dropped", slow*10*time.Second); err != nil {
		t.Fatal(err)
	}
	c := panel{3, 800, 480}.config()
	c.Buzzers[0].DutyPercent = 10
	raw, err := config.Serialize(c)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := opendisplay.Open(s.Display.Connect(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := dev.WriteConfig(raw); err != nil {
		t.Fatal(err)
	}
	_ = dev.Close()
	// Step 2: The first s shows the new values and sends nothing.
	if err := term.SendKeys("s"); err != nil {
		t.Fatal(err)
	}
	err = term.WaitForStable(func(s tuitest.Screen) bool {
		txt := s.Text()
		return strings.Contains(txt, "Nothing sent:") && strings.Contains(txt, "4 inks") && strings.Contains(txt, "10%")
	}, slow*20*time.Second)
	if err != nil {
		t.Fatalf("%v\n%s", err, term.Screen().Text())
	}
	if n := len(s.Display.Uploads()); n != 0 {
		t.Errorf("%d uploads before the second s, want none", n)
	}
	// Step 3: The second s sends the frame of the new panel.
	if err := term.SendKeys("s"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("Full refresh in", slow*20*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, term.Screen().Text())
	}
	quit(t, term)
}

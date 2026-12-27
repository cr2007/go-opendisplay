package main

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
	"github.com/godbus/dbus/v5"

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

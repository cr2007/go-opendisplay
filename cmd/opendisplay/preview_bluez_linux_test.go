package main

import (
	"strings"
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

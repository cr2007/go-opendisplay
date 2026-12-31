package ble

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/godbus/dbus/v5"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

const heldCall = 400 * time.Millisecond

// openSim connects to the fake display and opens it with no key.
func openSim(t *testing.T) *opendisplay.Device {
	t.Helper()
	c, err := Connect(findSim(t))
	if err != nil {
		t.Fatal(err)
	}
	d, err := opendisplay.Open(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// showBar updates d to a picture with a bar of the given width.
func showBar(d *opendisplay.Device, s *imaging.PartialState, width int) (opendisplay.UpdateResult, error) {
	p := image.NewPaletted(image.Rect(0, 0, 800, 480), color.Palette{color.White, color.Black})
	for x := range width {
		p.SetColorIndex(x, 100, 1)
	}
	data, err := imaging.EncodeImage(p, imaging.SchemeMono)
	if err != nil {
		return 0, err
	}
	return d.Update(p, opendisplay.Frame{Data: data, Compressed: imaging.Compress(data)}, s,
		opendisplay.UploadOptions{Pipe: true, Partial: imaging.PartialRegions, Scheme: imaging.SchemeMono})
}

// mustShow updates d as [showBar] and checks the result.
func mustShow(t *testing.T, d *opendisplay.Device, s *imaging.PartialState, width int, want opendisplay.UpdateResult) {
	t.Helper()
	if got, err := showBar(d, s, width); err != nil || got != want {
		t.Fatalf("update: %v, %v; want %v", got, err, want)
	}
}

func TestSlowConnectAndDisconnectOnBlueZ(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		// Step 1: Update, wait with polls, and update again.
		d := openSim(t)
		var s imaging.PartialState
		mustShow(t, d, &s, 100, opendisplay.UpdatedFull)
		for range 5 {
			time.Sleep(20 * time.Millisecond)
			if _, err := d.ReadMSD(); err != nil {
				t.Fatal(err)
			}
		}
		mustShow(t, d, &s, 200, opendisplay.UpdatedPartial)
		// Step 2: Close must wait for the answer of BlueZ, and leave no link.
		start := time.Now()
		err := d.Close()
		took := time.Since(start)
		linked := connected(context.Background(), findSim(t).addr)
		badClose := err != nil || took < heldCall || linked
		if badClose {
			t.Errorf("Close gave %v after %v, linked %v; want no error after %v or more, and no link", err, took, linked, heldCall)
		}
		return
	}
	s := startSim(t)
	var connects, disconnects atomic.Int32
	s.Hook(func(_ uint32, method string) *dbus.Error {
		switch method {
		case "Connect":
			connects.Add(1)
		case "Disconnect":
			disconnects.Add(1)
		default:
			return nil
		}
		time.Sleep(heldCall)
		return nil
	})
	inChild(t, s.Bus)
	if c, d := connects.Load(), disconnects.Load(); c != 1 || d != 1 {
		t.Errorf("%d connects and %d disconnects, want 1 and 1", c, d)
	}
}

func TestDropInTheIdleTimeOnBlueZ(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") == "" {
		inChild(t, startSim(t).Bus)
		return
	}
	d := openSim(t)
	var s imaging.PartialState
	mustShow(t, d, &s, 100, opendisplay.UpdatedFull)
	// Step 1: Drop the link. Each call must say so, not wait for its time limit.
	bus, err := dbus.SystemBus()
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Object("org.bluez", macPath(bluezsim.Address)).Call("org.bluez.Device1.Disconnect", 0).Err; err != nil {
		t.Fatal(err)
	}
	kept := s
	_, pollErr := d.ReadMSD()
	_, updateErr := showBar(d, &s, 200)
	if !errors.Is(pollErr, opendisplay.ErrDisconnected) || !errors.Is(updateErr, opendisplay.ErrDisconnected) {
		t.Errorf("poll: %v, update: %v; want ErrDisconnected", pollErr, updateErr)
	}
	if err := d.Close(); err != nil {
		t.Errorf("Close after the drop: %v", err)
	}
	// Step 2: On a new link, the state from before the drop still gives a partial.
	d = openSim(t)
	mustShow(t, d, &kept, 200, opendisplay.UpdatedPartial)
	_ = d.Close()
}

func TestSlowConnectIsBelowTheLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		link, err := connectWithin(t.Context(), func() (int, error) { time.Sleep(10 * time.Second); return 1, nil },
			func() { t.Error("a cancel of a connect of 10 s") }, func(int) {})
		if err != nil || link != 1 {
			t.Errorf("a connect of 10 s gave %d, %v; want the link", link, err)
		}
		time.Sleep(10 * time.Second)
	})
}

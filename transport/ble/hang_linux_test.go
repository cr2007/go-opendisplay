package ble

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type fakeAdapter struct {
	hang    string
	release chan struct{}
	filters chan int
}

func (f *fakeAdapter) wait(method string) *dbus.Error {
	if method == f.hang {
		<-f.release
	}
	return nil
}

func (f *fakeAdapter) SetDiscoveryFilter(filter map[string]dbus.Variant) *dbus.Error {
	if f.filters != nil {
		f.filters <- len(filter)
	}
	return f.wait("SetDiscoveryFilter")
}

func (f *fakeAdapter) StartDiscovery() *dbus.Error { return f.wait("StartDiscovery") }

func (f *fakeAdapter) StopDiscovery() *dbus.Error { return f.wait("StopDiscovery") }

type fakeObjects struct{}

func (fakeObjects) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	return map[dbus.ObjectPath]map[string]map[string]dbus.Variant{}, nil
}

func privateBus(t *testing.T) string {
	exe, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	cmd := exec.Command(exe, "--session", "--nofork", "--print-address", "--address=unix:dir="+t.TempDir())
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(addr)
}

func busConn(t *testing.T, addr string) *dbus.Conn {
	c, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func fakeBlueZ(t *testing.T, addr string, a *fakeAdapter) *dbus.Conn {
	c := busConn(t, addr)
	if _, err := c.RequestName("org.bluez", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	if err := c.Export(a, adapterPath, "org.bluez.Adapter1"); err != nil {
		t.Fatal(err)
	}
	if err := c.Export(fakeObjects{}, "/", "org.freedesktop.DBus.ObjectManager"); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestScanEndsWhenBlueZHangs(t *testing.T) {
	addr := privateBus(t)
	old := busTimeout
	busTimeout = 200 * time.Millisecond
	t.Cleanup(func() { busTimeout = old })
	for hang, scanFor := range map[string]time.Duration{
		"SetDiscoveryFilter": time.Minute,
		"StartDiscovery":     time.Minute,
		"StopDiscovery":      100 * time.Millisecond,
	} {
		t.Run(hang, func(t *testing.T) {
			f := &fakeAdapter{hang: hang, release: make(chan struct{})}
			defer close(f.release)
			bluez := fakeBlueZ(t, addr, f)
			defer func() { _, _ = bluez.ReleaseName("org.bluez") }()
			ctx, cancel := context.WithTimeout(context.Background(), scanFor)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- scanBus(ctx, busConn(t, addr), func(Found) {}) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("scan still waits on %s after 5 s", hang)
			}
		})
	}
}

func TestCancelledFilterIsReset(t *testing.T) {
	// Step 1: end a scan while BlueZ still sets its filter.
	addr := privateBus(t)
	f := &fakeAdapter{hang: "SetDiscoveryFilter", release: make(chan struct{}), filters: make(chan int, 8)}
	defer close(f.release)
	fakeBlueZ(t, addr, f)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = scanBus(ctx, busConn(t, addr), func(Found) {}) }()
	if n := <-f.filters; n == 0 {
		t.Fatal("the scan set an empty filter")
	}
	cancel()
	// Step 2: the scan must send an empty filter.
	select {
	case n := <-f.filters:
		if n != 0 {
			t.Errorf("the scan left a filter with %d keys", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no reset of the filter after 5 s")
	}
}

func TestScanEndsWhenBusCloses(t *testing.T) {
	addr := privateBus(t)
	fakeBlueZ(t, addr, &fakeAdapter{})
	client := busConn(t, addr)
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- scanBus(context.Background(), client, func(Found) {})
	}()
	go func() {
		time.Sleep(200 * time.Millisecond)
		close(started)
		_ = client.Close()
	}()
	<-started
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("scan ended with no error after the bus closed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scan still runs 5 s after the bus closed")
	}
}

func TestScanEndsWhenBlueZRestarts(t *testing.T) {
	addr := privateBus(t)
	old := fakeBlueZ(t, addr, &fakeAdapter{})
	done := make(chan error, 1)
	go func() { done <- scanBus(context.Background(), busConn(t, addr), func(Found) {}) }()
	time.Sleep(200 * time.Millisecond)
	_ = old.Close()
	fakeBlueZ(t, addr, &fakeAdapter{})
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("scan ended with no error after BlueZ restarted")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scan still runs 5 s after BlueZ restarted")
	}
}

func TestScanTimeEndsInsideABlueZCall(t *testing.T) {
	addr := privateBus(t)
	f := &fakeAdapter{hang: "StartDiscovery", release: make(chan struct{})}
	defer close(f.release)
	fakeBlueZ(t, addr, f)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	client := busConn(t, addr)
	if err := scanRetry(ctx, func() error { return scanBus(ctx, client, func(Found) {}) }); err != nil {
		t.Fatalf("got %v, want no error: the scan ran until ctx ended", err)
	}
}

type lateObjects struct{ bus *dbus.Conn }

// GetManagedObjects gives no device, but first signals that one was added.
func (o lateObjects) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	_ = o.bus.Emit("/", "org.freedesktop.DBus.ObjectManager.InterfacesAdded", testDev,
		map[string]map[string]dbus.Variant{"org.bluez.Device1": testProps([]byte{3}, false)})
	return fakeObjects{}.GetManagedObjects()
}

func TestScanListensBeforeItReadsTheDeviceList(t *testing.T) {
	addr := privateBus(t)
	bluez := fakeBlueZ(t, addr, &fakeAdapter{})
	if err := bluez.Export(lateObjects{bluez}, "/", "org.freedesktop.DBus.ObjectManager"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	found := false
	if err := scanBus(ctx, busConn(t, addr), func(Found) { found = true; cancel() }); err != nil || !found {
		t.Fatalf("display added while the list was read: found %v, %v", found, err)
	}
}

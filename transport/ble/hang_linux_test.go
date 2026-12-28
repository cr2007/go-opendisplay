package ble

import (
	"bufio"
	"context"
	"errors"
	"fmt"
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
	start   func() *dbus.Error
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

func (f *fakeAdapter) StartDiscovery() *dbus.Error {
	if f.start != nil {
		return f.start()
	}
	return f.wait("StartDiscovery")
}

func (f *fakeAdapter) StopDiscovery() *dbus.Error { return f.wait("StopDiscovery") }

type fakeObjects map[dbus.ObjectPath]map[string]map[string]dbus.Variant

func (o fakeObjects) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	return o, nil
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
	const noAnswer = "BlueZ gave no answer in 200ms"
	for hang, tc := range map[string]struct {
		scanFor time.Duration
		want    string
	}{
		"SetDiscoveryFilter": {time.Minute, noAnswer},
		"StartDiscovery":     {time.Minute, noAnswer},
		"StopDiscovery":      {100 * time.Millisecond, "<nil>"},
	} {
		t.Run(hang, func(t *testing.T) {
			f := &fakeAdapter{hang: hang, release: make(chan struct{})}
			defer close(f.release)
			bluez := fakeBlueZ(t, addr, f)
			defer func() { _, _ = bluez.ReleaseName("org.bluez") }()
			ctx, cancel := context.WithTimeout(context.Background(), tc.scanFor)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- scanBus(ctx, busConn(t, addr), func(Found) {}) }()
			select {
			case err := <-done:
				if got := fmt.Sprint(err); got != tc.want {
					t.Errorf("BlueZ hangs in %s: error %q, want %q", hang, got, tc.want)
				}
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
	bus, done := busConn(t, addr), make(chan struct{})
	go func() { defer close(done); _ = scanBus(ctx, bus, func(Found) {}) }()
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
	// Step 3: the scan must not wait for the answer to the reset.
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the scan waits for the reset of its filter")
	}
}

func TestScanEndedDuringStart(t *testing.T) {
	// Step 1: start a BlueZ that gives no answer in 1 s.
	old := busTimeout
	busTimeout = time.Second
	t.Cleanup(func() { busTimeout = old })
	addr := privateBus(t)
	starts := make(chan func() *dbus.Error, 1)
	f := &fakeAdapter{release: make(chan struct{}), start: func() *dbus.Error { return (<-starts)() }}
	defer close(f.release)
	bluez := fakeBlueZ(t, addr, f)
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", addr)
	before := busClients(t, bluez)
	// Step 2: end the scan during its start, and let BlueZ then do each case.
	for _, tc := range []struct {
		name   string
		rounds int
		then   func() *dbus.Error
	}{
		{"discovery stops", 12, func() *dbus.Error {
			_ = bluez.Emit(adapterPath, "org.freedesktop.DBus.Properties.PropertiesChanged", "org.bluez.Adapter1",
				map[string]dbus.Variant{"Discovering": dbus.MakeVariant(false)}, []string{})
			return nil
		}},
		{"advert", 12, func() *dbus.Error {
			_ = bluez.Emit("/", "org.freedesktop.DBus.ObjectManager.InterfacesAdded", testDev,
				map[string]map[string]dbus.Variant{"org.bluez.Device1": testProps([]byte{3}, false)})
			return nil
		}},
		{"refusal", 1, func() *dbus.Error { return dbus.NewError("org.bluez.Error.NotReady", []any{"Resource Not Ready"}) }},
		{"no answer", 1, func() *dbus.Error { <-f.release; return nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range tc.rounds {
				ctx, cancel := context.WithCancel(context.Background())
				starts <- func() *dbus.Error { cancel(); time.Sleep(5 * time.Millisecond); return tc.then() }
				late := func(Found) { t.Error("a report after the end of the scan") }
				if err := scanRetry(ctx, func() error { return scanOnce(ctx, late) }); err != nil {
					t.Errorf("an ended scan gave %q, want no error", err)
				}
			}
		})
	}
	// Step 3: each scan must close its connection.
	for end := time.Now().Add(5 * time.Second); busClients(t, bluez) > before; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d connections stay open after the scans", busClients(t, bluez)-before)
		}
	}
}

// busClients gives the number of names on the bus of c.
func busClients(t *testing.T, c *dbus.Conn) int {
	t.Helper()
	var names []string
	if err := c.BusObject().Call("org.freedesktop.DBus.ListNames", 0).Store(&names); err != nil {
		t.Fatal(err)
	}
	return len(names)
}

func TestScanEndedByACachedReportStartsNothing(t *testing.T) {
	addr := privateBus(t)
	f := &fakeAdapter{start: func() *dbus.Error { t.Error("StartDiscovery after the end of the scan"); return nil }}
	bluez := fakeBlueZ(t, addr, f)
	if err := bluez.Export(fakeObjects{testDev: {"org.bluez.Device1": testProps([]byte{3}, true)}}, "/", "org.freedesktop.DBus.ObjectManager"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := scanBus(ctx, busConn(t, addr), func(Found) { cancel() }); err != nil && ctx.Err() == nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil {
		t.Fatal("no cached report")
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

func TestScanReadsAdvertsWhileTheStartWaits(t *testing.T) {
	old := startGrace
	startGrace = 50 * time.Millisecond
	t.Cleanup(func() { startGrace = old })
	addr := privateBus(t)
	starts := make(chan func(), 1)
	f := &fakeAdapter{release: make(chan struct{})}
	f.start = func() *dbus.Error { (<-starts)(); <-f.release; return nil }
	defer close(f.release)
	bluez := fakeBlueZ(t, addr, f)
	starts <- func() {
		_ = bluez.Emit("/", "org.freedesktop.DBus.ObjectManager.InterfacesAdded", testDev,
			map[string]map[string]dbus.Variant{"org.bluez.Device1": testProps([]byte{3}, false)})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	found := false
	_ = scanBus(ctx, busConn(t, addr), func(Found) { found = true; cancel() })
	if !found || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("an advert came while BlueZ held the start: found %v, %v", found, ctx.Err())
	}
}

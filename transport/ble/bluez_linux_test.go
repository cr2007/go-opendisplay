package ble

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"tinygo.org/x/bluetooth"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

func TestDropped(t *testing.T) {
	const bluez = ":1.5"
	const path = dbus.ObjectPath("/org/bluez/hci0/dev_00_11_22_33_44_55")
	sig := func(p dbus.ObjectPath, name, iface string, changes map[string]dbus.Variant) *dbus.Signal {
		return &dbus.Signal{Sender: bluez, Path: p, Name: name, Body: []any{iface, changes, []string{}}}
	}
	const pc = "org.freedesktop.DBus.Properties.PropertiesChanged"
	off := map[string]dbus.Variant{"Connected": dbus.MakeVariant(false)}
	for _, tc := range []struct {
		name string
		s    *dbus.Signal
		want bool
	}{
		{"connected false", sig(path, pc, "org.bluez.Device1", off), true},
		{"connected true", sig(path, pc, "org.bluez.Device1", map[string]dbus.Variant{"Connected": dbus.MakeVariant(true)}), false},
		{"other property", sig(path, pc, "org.bluez.Device1", map[string]dbus.Variant{"RSSI": dbus.MakeVariant(int16(-50))}), false},
		{"other device", sig(path+"0", pc, "org.bluez.Device1", off), false},
		{"other interface", sig(path, pc, "org.bluez.GattCharacteristic1", off), false},
		{"other signal", sig(path, "org.freedesktop.DBus.ObjectManager.InterfacesAdded", "org.bluez.Device1", off), false},
		{"short body", &dbus.Signal{Sender: bluez, Path: path, Name: pc, Body: []any{"org.bluez.Device1"}}, false},
		{"nil", nil, false},
		{"BlueZ left", &dbus.Signal{Sender: "org.freedesktop.DBus", Name: "org.freedesktop.DBus.NameOwnerChanged", Body: []any{"org.bluez", bluez, ""}}, true},
		{"forged end of BlueZ", &dbus.Signal{Sender: ":1.99", Name: "org.freedesktop.DBus.NameOwnerChanged", Body: []any{"org.bluez", bluez, ""}}, false},
		{"another client left", &dbus.Signal{Sender: "org.freedesktop.DBus", Name: "org.freedesktop.DBus.NameOwnerChanged", Body: []any{":1.7", ":1.7", ""}}, false},
		{"other sender", &dbus.Signal{Sender: ":1.99", Path: path, Name: pc, Body: []any{"org.bluez.Device1", off, []string{}}}, false},
	} {
		if got := dropped(tc.s, path, bluez); got != tc.want {
			t.Errorf("%s: dropped = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestNotifyValue(t *testing.T) {
	const bluez = ":1.5"
	const path = dbus.ObjectPath("/org/bluez/hci0/dev_00_11_22_33_44_55/service000a/char000b")
	const pc = "org.freedesktop.DBus.Properties.PropertiesChanged"
	val := map[string]dbus.Variant{"Value": dbus.MakeVariant([]byte{0x00, 0x40, 0x01})}
	sig := func(p dbus.ObjectPath, iface string, changes map[string]dbus.Variant) *dbus.Signal {
		return &dbus.Signal{Sender: bluez, Path: p, Name: pc, Body: []any{iface, changes, []string{}}}
	}
	if v, ok := notifyValue(sig(path, "org.bluez.GattCharacteristic1", val), path, bluez); !ok || string(v) != "\x00\x40\x01" {
		t.Fatalf("value: % x, %v", v, ok)
	}
	for name, s := range map[string]*dbus.Signal{
		"other characteristic": sig(path+"0", "org.bluez.GattCharacteristic1", val),
		"other interface":      sig(path, "org.bluez.Device1", val),
		"no value":             sig(path, "org.bluez.GattCharacteristic1", map[string]dbus.Variant{"Notifying": dbus.MakeVariant(true)}),
		"other signal":         {Path: path, Name: "org.freedesktop.DBus.ObjectManager.InterfacesAdded", Body: []any{"org.bluez.GattCharacteristic1", val}},
		"short body":           {Path: path, Name: pc, Body: []any{"org.bluez.GattCharacteristic1"}},
		"nil":                  nil,
		"other sender":         {Sender: ":1.99", Path: path, Name: pc, Body: []any{"org.bluez.GattCharacteristic1", val, []string{}}},
	} {
		if v, ok := notifyValue(s, path, bluez); ok {
			t.Errorf("%s: got % x", name, v)
		}
	}
}

// inChild runs the calling test again as a process whose system bus is addr.
// It reports true in that process.
func inChild(t *testing.T, addr string) bool {
	t.Helper()
	if os.Getenv("OD_BLE_CHILD") != "" {
		return true
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), "OD_BLE_CHILD=1", "DBUS_SYSTEM_BUS_ADDRESS="+addr)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	return false
}

func TestConnOnBlueZ(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		connChild(t)
		return
	}
	// Step 1: Fail the first Disconnect and watch the writes on the bus.
	s := bluezsim.Start(t, &config.Config{System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1}})
	var disconnects, stops atomic.Int32
	s.Hook(func(_ uint32, method string) *dbus.Error {
		if method == "StopNotify" {
			stops.Add(1)
		}
		if method != "Disconnect" || disconnects.Add(1) == 2 {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
		return dbus.NewError("org.bluez.Error.Failed", []any{"boom"})
	})
	monitor := busConn(t, s.Bus)
	if err := monitor.BusObject().Call("org.freedesktop.DBus.Monitoring.BecomeMonitor", 0, []string{"member='WriteValue'"}, uint32(0)).Err; err != nil {
		t.Fatal(err)
	}
	messages := make(chan *dbus.Message, 16)
	monitor.Eavesdrop(messages)
	// Step 2: Run the links in a child, then check the write types and the stops.
	inChild(t, s.Bus)
	var kinds []any
	for len(kinds) < 2 {
		select {
		case m := <-messages:
			if m.Type == dbus.TypeMethodCall {
				options, _ := m.Body[1].(map[string]dbus.Variant)
				kinds = append(kinds, options["type"].Value())
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("writes: %v", kinds)
		}
	}
	if !slices.Equal(kinds, []any{"request", "command"}) {
		t.Errorf("write types %v, want request with a response and command without", kinds)
	}
	if n := stops.Load(); n != 2 {
		t.Errorf("%d stops of the notifications, want 2: one Close and one Close after a drop", n)
	}
}

// connChild closes one link twice at once, then closes a link that dropped.
func connChild(t *testing.T) {
	dial := func() *Conn {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		f, err := Find(ctx, bluezsim.Address)
		if err != nil {
			t.Fatal(err)
		}
		c, err := Connect(f)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	closed := func(c *Conn) {
		for {
			select {
			case _, ok := <-c.Notifications():
				if !ok {
					return
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the notification channel stays open")
			}
		}
	}
	c := dial()
	for _, withResponse := range []bool{true, false} {
		if err := c.Write([]byte{0x00, 0x43}, withResponse); err != nil {
			t.Fatal(err)
		}
	}
	first := make(chan error)
	go func() { first <- c.Close() }()
	time.Sleep(100 * time.Millisecond)
	second := c.Close()
	if err := <-first; err == nil || fmt.Sprint(second) != err.Error() {
		t.Errorf("two Close calls gave %v and %v; want the disconnect error of the first one for both", err, second)
	}
	closed(c)
	c = dial()
	bus, err := dbus.SystemBus()
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Object("org.bluez", macPath(bluezsim.Address)).Call("org.bluez.Device1.Disconnect", 0).Err; err != nil {
		t.Fatal(err)
	}
	closed(c)
	if err := c.Close(); err != nil {
		t.Errorf("Close after a drop: %v, want no error", err)
	}
}

type fakeChar struct {
	bus  *dbus.Conn
	path dbus.ObjectPath
}

// StartNotify sends 2000 numbered values before it returns.
func (f fakeChar) StartNotify() *dbus.Error {
	for i := range uint32(2000) {
		v := map[string]dbus.Variant{"Value": dbus.MakeVariant(binary.LittleEndian.AppendUint32(nil, i))}
		_ = f.bus.Emit(f.path, "org.freedesktop.DBus.Properties.PropertiesChanged", "org.bluez.GattCharacteristic1", v, []string{})
	}
	return nil
}

func (fakeChar) StopNotify() *dbus.Error { return nil }

type charObjects struct{ path dbus.ObjectPath }

// GetManagedObjects lists one characteristic with a zero UUID.
func (o charObjects) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	return map[dbus.ObjectPath]map[string]map[string]dbus.Variant{o.path: {"org.bluez.GattCharacteristic1": {
		"UUID": dbus.MakeVariant(bluetooth.UUID{}.String())}}}, nil
}

func TestNotifyKeepsTheOrder(t *testing.T) {
	const path = dbus.ObjectPath("/org/bluez/hci0/dev_00_00_00_00_00_00/service0001/char0001")
	// Step 1: In the parent, export a characteristic that sends at StartNotify.
	if os.Getenv("OD_BLE_CHILD") == "" {
		addr := privateBus(t)
		bluez := busConn(t, addr)
		if _, err := bluez.RequestName("org.bluez", dbus.NameFlagDoNotQueue); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(bluez.Export(fakeChar{bluez, path}, path, "org.bluez.GattCharacteristic1"),
			bluez.Export(charObjects{path}, "/", "org.freedesktop.DBus.ObjectManager")); err != nil {
			t.Fatal(err)
		}
		inChild(t, addr)
		return
	}
	// Step 2: In the child, subscribe with a slow callback and check the order.
	got := make(chan uint32, 4000)
	stop, err := notify(t.Context(), &Conn{}, func(b []byte) {
		i := binary.LittleEndian.Uint32(b)
		if i%100 == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		got <- i
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for want := range uint32(2000) {
		select {
		case i := <-got:
			if i != want {
				t.Fatalf("value %d came in place %d", i, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%d of 2000 values", want)
		}
	}
}

func TestMaxFrameOnBlueZ(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		f, err := Find(ctx, bluezsim.Address)
		if err != nil {
			t.Fatal(err)
		}
		c, err := Connect(f)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		if n, p := c.MaxFrame(), c.NotifyPayload(); n != 20 || p != 20 {
			t.Errorf("MTU 23: MaxFrame %d, NotifyPayload %d; want 20 and 20", n, p)
		}
		return
	}
	s := bluezsim.Start(t, &config.Config{System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1}})
	s.SetMTU(23)
	inChild(t, s.Bus)
}

// startSim starts a fake BlueZ with a mono display.
func startSim(t *testing.T) *bluezsim.Sim {
	return bluezsim.Start(t, &config.Config{System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1}})
}

// findSim scans for the fake display.
func findSim(t *testing.T) Found {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	f, err := Find(ctx, bluezsim.Address)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestCloseOnAStuckBlueZ(t *testing.T) {
	for name, held := range map[string]string{"both": "StopNotify Disconnect", "StopNotify": "StopNotify"} {
		t.Run(name, func(t *testing.T) {
			if os.Getenv("OD_BLE_CHILD") != "" {
				disconnectGrace = time.Second
				c, err := Connect(findSim(t))
				if err != nil {
					t.Fatal(err)
				}
				start := time.Now()
				err = c.Close()
				if d := time.Since(start); d > 5*time.Second {
					t.Errorf("Close took %v with a grace of 1 s", d)
				}
				if (err != nil) != (os.Getenv("OD_HELD") != "StopNotify") {
					t.Errorf("Close gave %v", err)
				}
				return
			}
			s := startSim(t)
			release, asked := make(chan struct{}), make(chan struct{}, 8)
			t.Cleanup(func() { close(release) })
			s.Hook(func(_ uint32, method string) *dbus.Error {
				if method == "Disconnect" {
					asked <- struct{}{}
				}
				if strings.Contains(held, method) {
					<-release
				}
				return nil
			})
			t.Setenv("OD_HELD", held)
			inChild(t, s.Bus)
			if len(asked) == 0 {
				t.Error("BlueZ got no Disconnect")
			}
		})
	}
}

type heldProps struct{ release chan struct{} }

// Get gives no answer until release closes.
func (p heldProps) Get(string, string) (dbus.Variant, *dbus.Error) {
	<-p.release
	return dbus.MakeVariant(false), nil
}

func TestCancelEndsTheSharedLinkCheck(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := connect(ctx, Found{})
		if d := time.Since(start); d > 5*time.Second || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("connect gave %v after %v, want the context error at once", err, d)
		}
		return
	}
	addr := privateBus(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	bluez := fakeBlueZ(t, addr, &fakeAdapter{})
	if err := bluez.Export(heldProps{release}, macPath("00:00:00:00:00:00"), "org.freedesktop.DBus.Properties"); err != nil {
		t.Fatal(err)
	}
	inChild(t, addr)
}

type poweredProps struct {
	asked chan struct{}
	calls *atomic.Int32
}

// Disconnect counts the calls that end the link.
func (p poweredProps) Disconnect() *dbus.Error {
	p.calls.Add(1)
	return nil
}

// Get gives the properties of a linked device, but never answers the first question for Powered.
func (p poweredProps) Get(_, name string) (dbus.Variant, *dbus.Error) {
	switch name {
	case "Connected":
		return dbus.MakeVariant(true), nil
	case "Powered":
		select {
		case <-p.asked:
			return dbus.MakeVariant(true), nil
		default:
			close(p.asked)
			select {}
		}
	}
	return dbus.MakeVariant("00:00:00:00:00:00"), nil
}

func TestBusThatClosesInAConnectIsAnError(t *testing.T) {
	addr := os.Getenv("DBUS_SYSTEM_BUS_ADDRESS")
	if os.Getenv("OD_BLE_CHILD") == "" {
		inChild(t, privateBus(t))
		return
	}
	// Step 1: Hold tinygo in its first call of a connect.
	bluez, p := fakeBlueZ(t, addr, &fakeAdapter{}), poweredProps{make(chan struct{}), new(atomic.Int32)}
	for _, path := range []dbus.ObjectPath{adapterPath, macPath("00:00:00:00:00:00")} {
		if err := bluez.Export(p, path, "org.freedesktop.DBus.Properties"); err != nil {
			t.Fatal(err)
		}
	}
	if err := bluez.Export(p, macPath("00:00:00:00:00:00"), "org.bluez.Device1"); err != nil {
		t.Fatal(err)
	}
	if err := enable(); err != nil {
		t.Fatal(err)
	}
	// Step 2: Close the bus; the connect must give an error and end the link that BlueZ has.
	go func() {
		<-p.asked
		closeBus()
	}()
	const want = "the D-Bus connection closed in the connect"
	if _, err := connect(t.Context(), Found{}); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("a connect on a bus that closed gave %v, want %q", err, want)
	}
	if n := p.calls.Load(); n != 1 {
		t.Errorf("%d Disconnect calls after the bus closed, want 1", n)
	}
	// Step 3: The next connect must use a new connection to the bus.
	if _, err := connect(t.Context(), Found{}); err == nil || errors.Is(err, dbus.ErrClosed) {
		t.Errorf("the next connect gave %v, want an error of this fake, which has no service", err)
	}
}

// closeBus closes the D-Bus connection that this process shares.
func closeBus() {
	if bus, err := dbus.SystemBus(); err == nil {
		_ = bus.Close()
	}
}

func TestConnectAfterTheBusClosed(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") == "" {
		inChild(t, startSim(t).Bus)
		return
	}
	// Step 1: Close the bus while a link is open.
	f := findSim(t)
	c, err := connect(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	closeBus()
	if !notesClose(c) {
		t.Fatal("the link did not see that the bus closed")
	}
	_ = c.Close()
	// Step 2: The next connect must work, and must find no link that is still open.
	if c, err = connect(t.Context(), f); err != nil {
		t.Fatalf("the connect after the bus closed gave %v", err)
	}
	defer c.Close()
	if c.Shared() {
		t.Error("Close left the link of the closed bus open")
	}
}

type unlinkedProps struct{ calls *atomic.Int32 }

// Connect closes the D-Bus connection of the caller.
func (unlinkedProps) Connect() *dbus.Error {
	closeBus()
	return nil
}

// Disconnect counts the calls that end the link.
func (p unlinkedProps) Disconnect() *dbus.Error {
	p.calls.Add(1)
	return nil
}

// Get says that the device has no link.
func (unlinkedProps) Get(_, name string) (dbus.Variant, *dbus.Error) {
	if name == "Address" {
		return dbus.MakeVariant("00:00:00:00:00:00"), nil
	}
	return dbus.MakeVariant(name != "Connected"), nil
}

func TestBusThatClosesInTheLinkEndsTheLink(t *testing.T) {
	addr := os.Getenv("DBUS_SYSTEM_BUS_ADDRESS")
	if os.Getenv("OD_BLE_CHILD") == "" {
		inChild(t, privateBus(t))
		return
	}
	bluez, p := fakeBlueZ(t, addr, &fakeAdapter{}), unlinkedProps{new(atomic.Int32)}
	device := macPath("00:00:00:00:00:00")
	for _, path := range []dbus.ObjectPath{adapterPath, device} {
		if err := bluez.Export(p, path, "org.freedesktop.DBus.Properties"); err != nil {
			t.Fatal(err)
		}
	}
	if err := bluez.Export(p, device, "org.bluez.Device1"); err != nil {
		t.Fatal(err)
	}
	if _, err := connect(t.Context(), Found{}); err == nil {
		t.Error("a connect on a bus that closed gave no error")
	}
	if n := p.calls.Load(); n != 1 {
		t.Errorf("%d Disconnect calls after the bus closed, want 1", n)
	}
}

func TestBusThatClosesInTheSetupEndsTheLink(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		ask, f := make(chan os.Signal, 1), findSim(t)
		signal.Notify(ask, syscall.SIGUSR1)
		go func() {
			<-ask
			closeBus()
		}()
		if c, err := connect(t.Context(), f); err == nil {
			_ = c.Close()
			t.Error("a setup on a bus that closed gave no error")
		}
		if connected(t.Context(), f.addr) {
			t.Error("the link stays open after the connect failed")
		}
		return
	}
	// Step 1: Hold StartNotify until the client has closed its bus.
	s, left := startSim(t), make(chan struct{})
	closeLeft := sync.OnceFunc(func() { close(left) })
	t.Cleanup(closeLeft)
	s.Hook(func(who uint32, method string) *dbus.Error {
		if method != "StartNotify" {
			return nil
		}
		s.Log(func(_ uint32, event string) {
			if event == "gone" {
				closeLeft()
			}
		})
		_ = syscall.Kill(int(who), syscall.SIGUSR1)
		<-left
		return nil
	})
	inChild(t, s.Bus)
}

func TestWatchClosesALinkOfAClosedBus(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") == "" {
		inChild(t, startSim(t).Bus)
		return
	}
	old, err := connect(t.Context(), findSim(t))
	if err != nil {
		t.Fatal(err)
	}
	old.stop()
	for _, bus := range []string{os.Getenv("DBUS_SYSTEM_BUS_ADDRESS"), "unix:path=/nonexistent"} {
		closeBus()
		t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", bus)
		c := &Conn{dev: old.dev, notes: make(chan []byte), gone: make(chan struct{}), found: old.found, addr: old.addr}
		stop := watch(c)
		if !notesClose(c) {
			t.Errorf("the watch keeps a link that can send nothing; the next bus is %s", bus)
		}
		stop()
	}
}

func TestCancelEndsAConnectOnAHungBus(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		f, done := findSim(t), make(chan struct{})
		disconnectGrace = 200 * time.Millisecond
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		go func() {
			defer close(done)
			if _, err := connect(ctx, f); err == nil {
				t.Error("a connect on a hung bus gave no error")
			}
		}()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Error("a connect with a limit of 500 ms still runs after 20 s")
		}
		return
	}
	s := startSim(t)
	var daemon uint32
	if err := busConn(t, s.Bus).BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, "org.freedesktop.DBus").Store(&daemon); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(int(daemon), syscall.SIGCONT) })
	s.Hook(func(_ uint32, method string) *dbus.Error {
		if method == "Connect" {
			_ = syscall.Kill(int(daemon), syscall.SIGSTOP)
		}
		return nil
	})
	inChild(t, s.Bus)
}

func TestCancelEndsTheDiscovery(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		f := findSim(t)
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := connect(ctx, f)
		if d := time.Since(start); d > 5*time.Second || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("connect gave %v after %v, want the context error at once", err, d)
		}
		return
	}
	s := startSim(t)
	s.Unresolved()
	inChild(t, s.Bus)
}

func TestCancelledScanLeavesNoDiscovery(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		// Step 1: end a scan while BlueZ still starts its discovery.
		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGUSR1)
		defer cancel()
		_ = Scan(ctx, func(Found) {})
		// Step 2: the next scan must find the display.
		findSim(t)
		return
	}
	// Step 3: no client may leave the bus with a discovery that it did not stop.
	s := startSim(t)
	var starts, stops, left atomic.Int32
	s.Hook(func(who uint32, method string) *dbus.Error {
		switch {
		case method == "StopDiscovery":
			stops.Add(1)
		case method == "StartDiscovery" && starts.Add(1) == 1:
			_ = syscall.Kill(int(who), syscall.SIGUSR1)
			time.Sleep(600 * time.Millisecond)
		}
		return nil
	})
	s.Log(func(_ uint32, event string) {
		if event == "gone" && starts.Load() > stops.Load() {
			left.Add(1)
		}
	})
	inChild(t, s.Bus)
	if left.Load() > 0 {
		t.Error("a client left the bus with an open discovery")
	}
	if n := starts.Load(); n < 2 {
		t.Errorf("%d starts of a discovery, want one for each scan", n)
	}
}

func TestForeignSignalDuringConnect(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		c, err := Connect(findSim(t))
		if err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
		return
	}
	s := startSim(t)
	other := busConn(t, s.Bus)
	s.Hook(func(_ uint32, method string) *dbus.Error {
		if method == "Connect" {
			_ = other.Emit("/x", "org.freedesktop.DBus.Properties.PropertiesChanged")
			time.Sleep(200 * time.Millisecond)
		}
		return nil
	})
	inChild(t, s.Bus)
}

func TestDropHandlerKnowsTheLinkInSetup(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		f, done := findSim(t), make(chan struct{})
		go func() {
			defer close(done)
			if c, err := Connect(f); err == nil {
				_ = c.Close()
			}
		}()
		for {
			connsMu.Lock()
			n := len(conns)
			connsMu.Unlock()
			select {
			case <-done:
				t.Fatal("the drop handler did not know the link before the setup ended")
			case <-time.After(10 * time.Millisecond):
			}
			if n > 0 {
				<-done
				return
			}
		}
	}
	s := startSim(t)
	s.Hook(func(_ uint32, method string) *dbus.Error {
		if method == "StartNotify" {
			time.Sleep(time.Second)
		}
		return nil
	})
	inChild(t, s.Bus)
}

func TestConnectRefusesAServiceWithNoCharacteristic(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		c, err := Connect(findSim(t))
		if err == nil {
			_ = c.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "find the display characteristic") {
			t.Fatalf("connect to a service with no characteristic: %v, want the characteristic error", err)
		}
		return
	}
	s := startSim(t)
	s.NoCharacteristic()
	inChild(t, s.Bus)
}

func TestConnectFindsARemovedDevice(t *testing.T) {
	for _, at := range []string{"connect", "discovery"} {
		t.Run(at, func(t *testing.T) {
			if os.Getenv("OD_BLE_CHILD") != "" {
				c, err := Connect(findSim(t))
				if err != nil {
					t.Fatal(err)
				}
				_ = c.Close()
				return
			}
			// Step 1: Remove the device once, in the Connect call or while its services resolve.
			s := startSim(t)
			var removed atomic.Bool
			if at == "connect" {
				s.Hook(func(_ uint32, method string) *dbus.Error {
					if method != "Connect" || removed.Swap(true) {
						return nil
					}
					s.Remove()
					return dbus.NewError("org.bluez.Error.Failed", []any{"br-connection-canceled"})
				})
			} else {
				s.Unresolved()
				s.Log(func(_ uint32, event string) {
					if event == "connect" && !removed.Swap(true) {
						time.AfterFunc(100*time.Millisecond, s.Remove)
					}
				})
			}
			// Step 2: Connect in a child.
			inChild(t, s.Bus)
			if !removed.Load() {
				t.Error("the device was not removed")
			}
		})
	}
}

func TestHeldWriteEnds(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		c, err := Connect(findSim(t))
		if err != nil {
			t.Fatal(err)
		}
		disconnectGrace = time.Second
		time.AfterFunc(200*time.Millisecond, func() { _ = c.Close() })
		done := make(chan error, 1)
		go func() { done <- c.Write([]byte{0x00, 0x43}, true) }()
		select {
		case err := <-done:
			if err == nil {
				t.Error("a write that BlueZ holds gave no error")
			}
		case <-time.After(10 * time.Second):
			t.Error("a held write still runs 10 s after Close")
		}
		return
	}
	s := startSim(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	s.Hook(func(_ uint32, method string) *dbus.Error {
		if method == "WriteValue" || method == "Disconnect" {
			<-release
		}
		return nil
	})
	inChild(t, s.Bus)
}

func TestOpenOnAHeldMTU(t *testing.T) {
	key := make([]byte, 16)
	if os.Getenv("OD_BLE_CHILD") != "" {
		c, err := Connect(findSim(t))
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		done := make(chan error, 1)
		go func() { _, err := opendisplay.Open(c, key); done <- err }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("open: %v", err)
			}
		case <-time.After(15 * time.Second):
			t.Error("Open still waits after 15 s")
		}
		return
	}
	s := startSim(t)
	if err := s.Display.SetKey(key); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	s.Log(func(_ uint32, event string) {
		if event == "notify" {
			_ = s.HoldMTU(release)
		}
	})
	inChild(t, s.Bus)
}

func TestLinkClosesWhenBlueZRestarts(t *testing.T) {
	if os.Getenv("OD_BLE_CHILD") != "" {
		c, err := Connect(findSim(t))
		if err != nil {
			t.Fatal(err)
		}
		d, err := opendisplay.Open(c, nil)
		if err != nil {
			t.Fatal(err)
		}
		closed := time.After(5 * time.Second)
		for open := true; open; {
			select {
			case _, open = <-c.Notifications():
			case <-closed:
				t.Fatal("the link is open 4 s after BlueZ restarted")
			}
		}
		if _, err := d.FirmwareVersion(); !errors.Is(err, opendisplay.ErrDisconnected) {
			t.Errorf("a command after the restart gave %v, want ErrDisconnected", err)
		}
		return
	}
	s := startSim(t)
	s.Log(func(_ uint32, event string) {
		if event != "notify" {
			return
		}
		time.AfterFunc(time.Second, func() {
			s.Quit()
			if b, err := dbus.Connect(s.Bus); err == nil {
				_, _ = b.RequestName("org.bluez", dbus.NameFlagDoNotQueue)
			}
		})
	})
	inChild(t, s.Bus)
}

func TestScanFindsADisplayThatConnectsDuringIt(t *testing.T) {
	s := startSim(t)
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", s.Bus)
	other := busConn(t, s.Bus)
	s.Hook(func(_ uint32, method string) *dbus.Error {
		if method == "StartDiscovery" {
			_ = other.Object("org.bluez", macPath(bluezsim.Address)).Call("org.bluez.Device1.Connect", 0).Err
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got Found
	_ = scanOnce(ctx, func(f Found) { got = f; cancel() })
	if got.Address != bluezsim.Address || !got.Cached {
		t.Fatalf("another program connected during the scan: got %+v, want a cached report", got)
	}
}

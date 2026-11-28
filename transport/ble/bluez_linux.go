package ble

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"tinygo.org/x/bluetooth"
)

// watch closes c when BlueZ reports that the link dropped. tinygo reports a
// disconnect only when this program starts it (gap_linux.go:533-541), so a
// reboot or a timeout of the display never closed c. BlueZ sends
// PropertiesChanged on the device object when Connected changes
// (org.bluez.Device(5), "boolean Connected"). The returned func stops the watch.
func watch(c *Conn) func() {
	// SystemBus is the shared connection that tinygo uses too (adapter_linux.go:50).
	bus, err := dbus.SystemBus()
	if err != nil {
		return func() {}
	}
	path := devicePath(c)
	match := []dbus.MatchOption{dbus.WithMatchObjectPath(path),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")}
	if bus.AddMatchSignal(match...) != nil {
		return func() {}
	}
	// godbus never blocks on a full channel (default_handler.go:320-336).
	ch := make(chan *dbus.Signal, 16)
	bus.Signal(ch)
	stop := make(chan struct{})
	go func() {
		defer func() { bus.RemoveSignal(ch); _ = bus.RemoveMatchSignal(match...) }()
		// The link can drop before the match is in place.
		if ok, err := c.dev.Connected(); err == nil && !ok {
			c.shut()
			return
		}
		for {
			select {
			case <-stop:
				return
			case s, ok := <-ch:
				if !ok || dropped(s, path) {
					c.shut()
					return
				}
			}
		}
	}()
	return sync.OnceFunc(func() { close(stop) })
}

// dropped reports a PropertiesChanged signal that sets Connected to false on
// the device at path. The body is (interface, changed, invalidated).
func dropped(s *dbus.Signal, path dbus.ObjectPath) bool {
	if s == nil || s.Path != path || s.Name != "org.freedesktop.DBus.Properties.PropertiesChanged" || len(s.Body) < 2 {
		return false
	}
	if iface, _ := s.Body[0].(string); iface != "org.bluez.Device1" {
		return false
	}
	changed, _ := s.Body[1].(map[string]dbus.Variant)
	v, ok := changed["Connected"]
	up, isBool := v.Value().(bool)
	return ok && isBool && !up
}

// endDiscovery ends the BlueZ discovery of this program. When another
// program ends its discovery, tinygo's Scan can return "scan was stopped
// unexpectedly" without a StopDiscovery call (gap_linux.go:330-336), and
// StopScan cannot help (gap_linux.go:366-373). Then each later
// StartDiscovery fails with "Operation already in progress".
// The StartDiscovery of tinygo can still be on its way, and BlueZ ends a
// discovery after the reply, so it tries 3 times and then waits.
// shortcut: fixed waits on an error path only; watch Discovering if they are too slow.
func endDiscovery() {
	bus, err := dbus.SystemBus()
	if err != nil {
		return
	}
	for range 3 {
		if bus.Object("org.bluez", "/org/bluez/hci0").Call("org.bluez.Adapter1.StopDiscovery", 0).Err == nil {
			time.Sleep(time.Second)
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// cancelConnect asks BlueZ to end a pending connect to addr. BlueZ answers a
// Disconnect at once; the 5 s limit covers a bus that does not.
func cancelConnect(addr bluetooth.Address) {
	bus, err := dbus.SystemBus()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = bus.Object("org.bluez", macPath(addr.MAC.String())).CallWithContext(ctx, "org.bluez.Device1.Disconnect", 0).Err
}

// connected reports that BlueZ has a link to addr now.
func connected(addr bluetooth.Address) bool {
	bus, err := dbus.SystemBus()
	if err != nil {
		return false
	}
	v, err := bus.Object("org.bluez", macPath(addr.MAC.String())).GetProperty("org.bluez.Device1.Connected")
	b, _ := v.Value().(bool)
	return err == nil && b
}

// notify subscribes to the Value of the characteristic, in order. tinygo
// hands godbus an unbuffered channel (gattc_linux.go:260), and godbus sends a
// signal from a new goroutine when the channel is not ready
// (default_handler.go:320-337). Under CPU load the notifications then arrive
// out of order, and the session refuses an older counter as a replay (7 of 8
// config reads failed at load 17). One goroutine that reads a buffered
// channel keeps the order. The returned func ends the subscription.
func notify(c *Conn, cb func([]byte)) (func(), error) {
	bus, err := dbus.SystemBus()
	if err != nil {
		return nil, err
	}
	path, err := charPath(bus, devicePath(c), c.char.UUID().String())
	if err != nil {
		return nil, err
	}
	match := []dbus.MatchOption{dbus.WithMatchObjectPath(path),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")}
	if err := bus.AddMatchSignal(match...); err != nil {
		return nil, err
	}
	// The shared connection gets the signals of every match rule, such as
	// the scan adverts, so the buffer is large.
	ch := make(chan *dbus.Signal, 4096)
	bus.Signal(ch)
	obj := bus.Object("org.bluez", path)
	if err := obj.Call("org.bluez.GattCharacteristic1.StartNotify", 0).Err; err != nil {
		bus.RemoveSignal(ch)
		_ = bus.RemoveMatchSignal(match...)
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case s, ok := <-ch:
				if !ok {
					return
				}
				if v, ok := notifyValue(s, path); ok {
					cb(v)
				}
			}
		}
	}()
	return sync.OnceFunc(func() {
		_ = obj.Call("org.bluez.GattCharacteristic1.StopNotify", 0).Err
		bus.RemoveSignal(ch)
		_ = bus.RemoveMatchSignal(match...)
		close(done)
	}), nil
}

// devicePath is the BlueZ object of the device: DefaultAdapter is hci0
// (adapter_linux.go:15) and the device is dev_ plus the MAC (gap_linux.go:447).
func devicePath(c *Conn) dbus.ObjectPath { return macPath(c.dev.Address.MAC.String()) }

func macPath(mac string) dbus.ObjectPath {
	return dbus.ObjectPath("/org/bluez/hci0/dev_" + strings.ReplaceAll(mac, ":", "_"))
}

// charPath finds the object of the characteristic with uuid below dev.
func charPath(bus *dbus.Conn, dev dbus.ObjectPath, uuid string) (dbus.ObjectPath, error) {
	var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	if err := bus.Object("org.bluez", "/").Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objs); err != nil {
		return "", err
	}
	for p, ifaces := range objs {
		props, ok := ifaces["org.bluez.GattCharacteristic1"]
		if u, _ := props["UUID"].Value().(string); ok && strings.HasPrefix(string(p), string(dev)+"/") && strings.EqualFold(u, uuid) {
			return p, nil
		}
	}
	return "", fmt.Errorf("characteristic %s not found in BlueZ", uuid)
}

// notifyValue returns the new Value from a PropertiesChanged signal of the
// characteristic at path. The body is (interface, changed, invalidated).
func notifyValue(s *dbus.Signal, path dbus.ObjectPath) ([]byte, bool) {
	if s == nil || s.Path != path || s.Name != "org.freedesktop.DBus.Properties.PropertiesChanged" || len(s.Body) < 2 {
		return nil, false
	}
	if iface, _ := s.Body[0].(string); iface != "org.bluez.GattCharacteristic1" {
		return nil, false
	}
	changed, _ := s.Body[1].(map[string]dbus.Variant)
	v, ok := changed["Value"].Value().([]byte)
	return v, ok
}

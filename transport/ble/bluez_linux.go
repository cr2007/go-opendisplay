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

func watch(c *Conn) func() {
	bus, err := dbus.SystemBus()
	if err != nil {
		return func() {}
	}
	path, owner := devicePath(c), bluezOwner(bus)
	match := []dbus.MatchOption{dbus.WithMatchObjectPath(path),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")}
	if bus.AddMatchSignal(match...) != nil {
		return func() {}
	}
	ch := make(chan *dbus.Signal, 16)
	bus.Signal(ch)
	stop := make(chan struct{})
	go func() {
		defer func() { bus.RemoveSignal(ch); _ = bus.RemoveMatchSignal(match...) }()
		if ok, err := c.dev.Connected(); err == nil && !ok {
			c.shut()
			return
		}
		for {
			select {
			case <-stop:
				return
			case s, ok := <-ch:
				if !ok || dropped(s, path, owner) {
					c.shut()
					return
				}
			}
		}
	}()
	return sync.OnceFunc(func() { close(stop) })
}

// changed returns the changed properties of iface when s is a
// PropertiesChanged signal that BlueZ (owner) sent for path.
func changed(s *dbus.Signal, path dbus.ObjectPath, owner, iface string) (map[string]dbus.Variant, bool) {
	if s == nil || s.Sender != owner || s.Path != path || s.Name != "org.freedesktop.DBus.Properties.PropertiesChanged" || len(s.Body) < 2 {
		return nil, false
	}
	if i, _ := s.Body[0].(string); i != iface {
		return nil, false
	}
	m, ok := s.Body[1].(map[string]dbus.Variant)
	return m, ok
}

func dropped(s *dbus.Signal, path dbus.ObjectPath, owner string) bool {
	props, _ := changed(s, path, owner, "org.bluez.Device1")
	v, ok := props["Connected"]
	up, isBool := v.Value().(bool)
	return ok && isBool && !up
}

func endDiscovery() {
	bus, err := dbus.SystemBus()
	if err != nil {
		return
	}
	a := bus.Object("org.bluez", "/org/bluez/hci0")
	awaitStopped(func() { a.Call("org.bluez.Adapter1.StopDiscovery", 0) }, func() bool {
		v, err := a.GetProperty("org.bluez.Adapter1.Discovering")
		on, _ := v.Value().(bool)
		return err == nil && on
	}, 1500*time.Millisecond)
}

func cancelConnect(addr bluetooth.Address) {
	bus, err := dbus.SystemBus()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = bus.Object("org.bluez", macPath(addr.MAC.String())).CallWithContext(ctx, "org.bluez.Device1.Disconnect", 0).Err
}

func connected(addr bluetooth.Address) bool {
	bus, err := dbus.SystemBus()
	if err != nil {
		return false
	}
	v, err := bus.Object("org.bluez", macPath(addr.MAC.String())).GetProperty("org.bluez.Device1.Connected")
	b, _ := v.Value().(bool)
	return err == nil && b
}

func notify(c *Conn, cb func([]byte)) (func(), error) {
	bus, err := dbus.SystemBus()
	if err != nil {
		return nil, err
	}
	path, err := charPath(bus, devicePath(c), c.char.UUID().String())
	if err != nil {
		return nil, err
	}
	owner := bluezOwner(bus)
	match := []dbus.MatchOption{dbus.WithMatchObjectPath(path),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")}
	if err := bus.AddMatchSignal(match...); err != nil {
		return nil, err
	}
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
				if v, ok := notifyValue(s, path, owner); ok {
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

// bluezOwner returns the unique bus name of BlueZ, or "" when it is not on the bus.
func bluezOwner(bus *dbus.Conn) string {
	var owner string
	_ = bus.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, "org.bluez").Store(&owner)
	return owner
}

func devicePath(c *Conn) dbus.ObjectPath { return macPath(c.dev.Address.MAC.String()) }

func macPath(mac string) dbus.ObjectPath {
	return dbus.ObjectPath("/org/bluez/hci0/dev_" + strings.ReplaceAll(mac, ":", "_"))
}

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

func notifyValue(s *dbus.Signal, path dbus.ObjectPath, owner string) ([]byte, bool) {
	props, _ := changed(s, path, owner, "org.bluez.GattCharacteristic1")
	v, ok := props["Value"].Value().([]byte)
	return v, ok
}

func awaitStopped(stop func(), discovering func() bool, limit time.Duration) {
	for end := time.Now().Add(limit); ; time.Sleep(50 * time.Millisecond) {
		stop()
		if !discovering() || time.Now().After(end) {
			return
		}
	}
}

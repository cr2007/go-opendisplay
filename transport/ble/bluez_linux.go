package ble

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"tinygo.org/x/bluetooth"
)

var busTimeout = 30 * time.Second

// call runs a BlueZ method. It stops after busTimeout, with an error that says
// so, or when ctx ends.
func call(ctx context.Context, o dbus.BusObject, method string, args ...any) *dbus.Call {
	limit := busTimeout
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	c := o.CallWithContext(limited, method, 0, args...)
	if ctx.Err() == nil && errors.Is(c.Err, context.DeadlineExceeded) {
		c.Err = fmt.Errorf("BlueZ gave no answer in %s", limit)
	}
	return c
}

// newAdapter starts a tinygo adapter on the present D-Bus connection. tinygo keeps that
// connection, so each connect takes a new adapter (ADR 8 item 38).
func newAdapter() (*bluetooth.Adapter, error) {
	a := bluetooth.NewAdapter("hci0")
	a.SetConnectionStateHandler(onDrop)
	return a, a.Enable()
}

// refused reports whether err is an answer of BlueZ, and not a fault of the D-Bus connection.
func refused(err error) bool {
	var answer dbus.Error
	return errors.As(err, &answer)
}

// linkDown reports whether the link of c is down, or its D-Bus connection is closed.
func linkDown(c *Conn) bool {
	up, err := c.dev.Connected()
	if err != nil {
		return !refused(err)
	}
	return !up
}

// watch closes c when BlueZ says that its device lost the link, or when the
// signal channel closes, or at once when it cannot watch. The function it gives
// stops the watch.
func watch(c *Conn) func() {
	// Step 1: match the property changes of the device.
	bus, err := dbus.SystemBus()
	if err != nil {
		c.shut()
		return func() {}
	}
	path, owner := devicePath(c), bluezOwner(bus)
	match := []dbus.MatchOption{dbus.WithMatchObjectPath(path),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")}
	restart := []dbus.MatchOption{dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, "org.bluez")}
	if bus.AddMatchSignal(match...) != nil {
		c.shut()
		return func() {}
	}
	_ = bus.AddMatchSignal(restart...)
	// Step 2: close c at a drop or a restart of BlueZ, or end at stop.
	ch := make(chan *dbus.Signal, 16)
	bus.Signal(ch)
	stop := make(chan struct{})
	go func() {
		defer func() {
			bus.RemoveSignal(ch)
			_ = bus.RemoveMatchSignal(match...)
			_ = bus.RemoveMatchSignal(restart...)
		}()
		if linkDown(c) {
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
	notOurChange := s == nil || s.Sender != owner || s.Path != path || s.Name != "org.freedesktop.DBus.Properties.PropertiesChanged" || len(s.Body) < 2
	if notOurChange {
		return nil, false
	}
	if i, _ := s.Body[0].(string); i != iface {
		return nil, false
	}
	m, ok := s.Body[1].(map[string]dbus.Variant)
	return m, ok
}

// dropped reports whether s says that the device at path is not connected, or
// that the BlueZ of the link left the bus.
func dropped(s *dbus.Signal, path dbus.ObjectPath, owner string) bool {
	bluezLeft := s != nil && s.Sender == "org.freedesktop.DBus" && s.Name == "org.freedesktop.DBus.NameOwnerChanged" &&
		len(s.Body) > 0 && s.Body[0] == "org.bluez"
	if bluezLeft {
		return true
	}
	props, _ := changed(s, path, owner, "org.bluez.Device1")
	v, ok := props["Connected"]
	up, isBool := v.Value().(bool)
	return ok && isBool && !up
}

// linkUp connects BlueZ to addr before tinygo does. tinygo then starts no signal
// reader, which panics on a signal of another bus client. It has no time limit.
func linkUp(addr bluetooth.Address) error {
	bus, err := dbus.SystemBus()
	if err != nil {
		return err
	}
	if err := bus.Object("org.bluez", macPath(addr.MAC.String())).Call("org.bluez.Device1.Connect", 0).Err; err != nil {
		return fmt.Errorf("bluetooth: failed to connect: %w", err)
	}
	return nil
}

// cancelConnect asks BlueZ to stop a connect to addr, on a D-Bus connection of its own. It
// waits disconnectGrace at most.
func cancelConnect(addr bluetooth.Address) {
	ctx, cancel := context.WithTimeout(context.Background(), disconnectGrace)
	defer cancel()
	bus, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return
	}
	defer bus.Close()
	_ = call(ctx, bus.Object("org.bluez", macPath(addr.MAC.String())), "org.bluez.Device1.Disconnect").Err
}

// connected reports whether BlueZ has a connection to addr. An error gives false.
func connected(ctx context.Context, addr bluetooth.Address) bool {
	bus, err := dbus.SystemBus()
	if err != nil {
		return false
	}
	var b bool
	err = call(ctx, bus.Object("org.bluez", macPath(addr.MAC.String())),
		"org.freedesktop.DBus.Properties.Get", "org.bluez.Device1", "Connected").Store(&b)
	return err == nil && b
}

// notify subscribes to the notifications of c.char on a buffered channel and
// calls cb with each value in order. The function it gives unsubscribes. It
// fails when BlueZ does not start the notifications, or when ctx ends first.
func notify(ctx context.Context, c *Conn, cb func([]byte)) (func(), error) {
	// Step 1: Find the characteristic.
	bus, err := dbus.SystemBus()
	if err != nil {
		return nil, err
	}
	path, err := charPath(ctx, bus, devicePath(c), c.char.UUID().String())
	if err != nil {
		return nil, err
	}
	// Step 2: Subscribe on a buffered channel, then start the notifications.
	owner := bluezOwner(bus)
	match := []dbus.MatchOption{dbus.WithMatchObjectPath(path),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")}
	if err := bus.AddMatchSignal(match...); err != nil {
		return nil, err
	}
	ch := make(chan *dbus.Signal, 4096)
	bus.Signal(ch)
	obj := bus.Object("org.bluez", path)
	if err := call(ctx, obj, "org.bluez.GattCharacteristic1.StartNotify").Err; err != nil {
		bus.RemoveSignal(ch)
		_ = bus.RemoveMatchSignal(match...)
		return nil, err
	}
	// Step 3: Give each value to cb, in order, until the stop.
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
		// Step 4: Stop, with half of the grace, so a held stop leaves time for the Disconnect.
		ctx, cancel := context.WithTimeout(context.Background(), disconnectGrace/2)
		defer cancel()
		_ = call(ctx, obj, "org.bluez.GattCharacteristic1.StopNotify").Err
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

// macPath gives the BlueZ object path of the device mac on hci0.
func macPath(mac string) dbus.ObjectPath {
	return dbus.ObjectPath("/org/bluez/hci0/dev_" + strings.ReplaceAll(mac, ":", "_"))
}

// charPath returns the object path of the characteristic uuid of the device
// dev. It fails when BlueZ does not list it, or when ctx ends first.
func charPath(ctx context.Context, bus *dbus.Conn, dev dbus.ObjectPath, uuid string) (dbus.ObjectPath, error) {
	var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	if err := call(ctx, bus.Object("org.bluez", "/"), "org.freedesktop.DBus.ObjectManager.GetManagedObjects").Store(&objs); err != nil {
		return "", err
	}
	for p, ifaces := range objs {
		props, ok := ifaces["org.bluez.GattCharacteristic1"]
		u, _ := props["UUID"].Value().(string)
		isTargetChar := ok && strings.HasPrefix(string(p), string(dev)+"/") && strings.EqualFold(u, uuid)
		if isTargetChar {
			return p, nil
		}
	}
	return "", fmt.Errorf("characteristic %s not found in BlueZ", uuid)
}

// notifyValue gives the bytes of a notification when s is one for path.
func notifyValue(s *dbus.Signal, path dbus.ObjectPath, owner string) ([]byte, bool) {
	props, _ := changed(s, path, owner, "org.bluez.GattCharacteristic1")
	v, ok := props["Value"].Value().([]byte)
	return v, ok
}

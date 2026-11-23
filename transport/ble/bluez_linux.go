package ble

import (
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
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
	// The same path that tinygo connects to: DefaultAdapter is hci0
	// (adapter_linux.go:15) and the device is dev_ plus the MAC (gap_linux.go:447).
	path := dbus.ObjectPath("/org/bluez/hci0/dev_" + strings.ReplaceAll(c.dev.Address.MAC.String(), ":", "_"))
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

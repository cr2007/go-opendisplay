package ble

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"tinygo.org/x/bluetooth"

	"github.com/cr2007/go-opendisplay/internal/termtext"
	"github.com/cr2007/go-opendisplay/protocol"
)

const adapterPath = dbus.ObjectPath("/org/bluez/hci0")

var serviceUUID = strings.ToLower(serviceID.String())

type scanState struct {
	owner   string
	devices map[dbus.ObjectPath]map[string]dbus.Variant
}

func newScanState(owner string) *scanState {
	return &scanState{owner: owner, devices: map[dbus.ObjectPath]map[string]dbus.Variant{}}
}

// start keeps the devices of the adapter from a GetManagedObjects reply and gives a
// cached report for each connected OpenDisplay: it sends no adverts.
func (st *scanState) start(objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant) []Found {
	var out []Found
	for p, ifaces := range objs {
		props, ok := ifaces["org.bluez.Device1"]
		if !ok || !strings.HasPrefix(string(p), string(adapterPath)+"/") {
			continue
		}
		st.devices[p] = props
		if up, _ := props["Connected"].Value().(bool); up {
			if f, ok := foundFrom(props, true); ok {
				out = append(out, f)
			}
		}
	}
	return out
}

// handle reads one D-Bus signal. It gives a report only for new advert data: a new
// device, or a change of ManufacturerData or RSSI. It fails when the scan stops
// or BlueZ restarts.
func (st *scanState) handle(s *dbus.Signal) (Found, bool, error) {
	// Step 1: fail when BlueZ restarts.
	bluezRestarted := s.Sender == "org.freedesktop.DBus" && s.Name == "org.freedesktop.DBus.NameOwnerChanged" &&
		len(s.Body) > 0 && s.Body[0] == "org.bluez"
	if bluezRestarted {
		return Found{}, false, errors.New("BlueZ restarted")
	}
	// Step 2: ignore signals of other senders.
	if s.Sender != st.owner || len(s.Body) < 2 {
		return Found{}, false, nil
	}
	// Step 3: update the device list and report.
	switch s.Name {
	case "org.freedesktop.DBus.ObjectManager.InterfacesAdded":
		p, _ := s.Body[0].(dbus.ObjectPath)
		ifaces, _ := s.Body[1].(map[string]map[string]dbus.Variant)
		props, ok := ifaces["org.bluez.Device1"]
		if !ok || !strings.HasPrefix(string(p), string(adapterPath)+"/") {
			return Found{}, false, nil
		}
		st.devices[p] = props
		f, ok := foundFrom(props, false)
		return f, ok, nil
	case "org.freedesktop.DBus.ObjectManager.InterfacesRemoved":
		p, _ := s.Body[0].(dbus.ObjectPath)
		if names, _ := s.Body[1].([]string); slices.Contains(names, "org.bluez.Device1") {
			delete(st.devices, p)
		}
		return Found{}, false, nil
	case "org.freedesktop.DBus.Properties.PropertiesChanged":
		iface, _ := s.Body[0].(string)
		changes, _ := s.Body[1].(map[string]dbus.Variant)
		if iface == "org.bluez.Adapter1" && s.Path == adapterPath {
			return Found{}, false, adapterStopped(changes)
		}
		return st.deviceChanged(s.Path, iface, changes)
	}
	return Found{}, false, nil
}

// deviceChanged merges changes into a known device.
// It gives a report when the advert data or the RSSI changed, and a cached report
// when the device connected: it then sends no more adverts.
func (st *scanState) deviceChanged(p dbus.ObjectPath, iface string, changes map[string]dbus.Variant) (Found, bool, error) {
	props, ok := st.devices[p]
	if iface != "org.bluez.Device1" || !ok {
		return Found{}, false, nil
	}
	for k, v := range changes {
		props[k] = v
	}
	_, md := changes["ManufacturerData"]
	_, rssi := changes["RSSI"]
	connected, _ := changes["Connected"].Value().(bool)
	advert := md || rssi
	if !advert && !connected {
		return Found{}, false, nil
	}
	f, ok := foundFrom(props, !advert)
	return f, ok, nil
}

// adapterStopped gives an error when the adapter is off or discovery stopped.
func adapterStopped(changes map[string]dbus.Variant) error {
	if on, ok := changes["Powered"].Value().(bool); ok && !on {
		return errors.New("bluetooth adapter is powered off")
	}
	if on, ok := changes["Discovering"].Value().(bool); ok && !on {
		return errors.New("scan was stopped unexpectedly")
	}
	return nil
}

// foundFrom makes a report from BlueZ device properties, with a name that is
// safe to print. It is false for a device that is not an OpenDisplay.
func foundFrom(props map[string]dbus.Variant, cached bool) (Found, bool) {
	addr, _ := props["Address"].Value().(string)
	mac, err := bluetooth.ParseMAC(addr)
	if err != nil {
		return Found{}, false
	}
	var msd []byte
	if m, ok := props["ManufacturerData"].Value().(map[uint16]dbus.Variant); ok {
		msd, _ = m[protocol.ManufacturerID].Value().([]byte)
	}
	uuids, _ := props["UUIDs"].Value().([]string)
	if msd == nil && !slices.ContainsFunc(uuids, func(u string) bool { return strings.EqualFold(u, serviceUUID) }) {
		return Found{}, false
	}
	a := bluetooth.Address{MACAddress: bluetooth.MACAddress{MAC: mac}}
	at, _ := props["AddressType"].Value().(string)
	a.SetRandom(at == "random")
	name, _ := props["Name"].Value().(string)
	name = termtext.Clean(name)
	rssi, _ := props["RSSI"].Value().(int16)
	return Found{Address: a.String(), Name: name, RSSI: rssi, MSD: slices.Clone(msd), Cached: cached, addr: a}, true
}

// listen subscribes to the BlueZ signals of a scan on a buffered channel, which keeps their order.
func listen(bus *dbus.Conn) (<-chan *dbus.Signal, func(), error) {
	match := [][]dbus.MatchOption{
		{dbus.WithMatchSender("org.bluez"), dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
			dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchPathNamespace(adapterPath)},
		{dbus.WithMatchSender("org.bluez"), dbus.WithMatchInterface("org.freedesktop.DBus.ObjectManager"),
			dbus.WithMatchMember("InterfacesAdded")},
		{dbus.WithMatchSender("org.bluez"), dbus.WithMatchInterface("org.freedesktop.DBus.ObjectManager"),
			dbus.WithMatchMember("InterfacesRemoved")},
		{dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchInterface("org.freedesktop.DBus"),
			dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, "org.bluez")},
	}
	var added [][]dbus.MatchOption
	stop := func() {
		for _, m := range added {
			_ = bus.RemoveMatchSignal(m...)
		}
	}
	for _, m := range match {
		if err := bus.AddMatchSignal(m...); err != nil {
			stop()
			return nil, nil, err
		}
		added = append(added, m)
	}
	ch := make(chan *dbus.Signal, 1024)
	bus.Signal(ch)
	return ch, func() { bus.RemoveSignal(ch); stop() }, nil
}

// scanOnce runs one BlueZ discovery on a D-Bus connection of its own (ADR 8 item
// 32) and reports new advert data until ctx ends. A connected display comes once,
// as a cached report.
func scanOnce(ctx context.Context, fn func(Found)) error {
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer bus.Close()
	return scanBus(ctx, bus, fn)
}

var startGrace = 2 * time.Second

// startDiscovery starts the discovery, also when ctx has ended. It then waits startGrace
// more for the answer, so that the scan can stop what BlueZ started. A start
// that fails after the end of ctx gives the error of ctx.
func startDiscovery(ctx context.Context, a dbus.BusObject) error {
	grace := startGrace
	late, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(grace, cancel) })()
	err := call(late, a, "org.bluez.Adapter1.StartDiscovery").Err
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// scanBus calls fn for each display report until ctx ends, then gives nil.
func scanBus(ctx context.Context, bus *dbus.Conn, fn func(Found)) error {
	// Step 1: listen for BlueZ signals before the device list is read.
	ch, stop, err := listen(bus)
	if err != nil {
		return err
	}
	defer stop()
	st := newScanState(bluezOwner(bus))
	a := bus.Object("org.bluez", adapterPath)
	defer a.Go("org.bluez.Adapter1.SetDiscoveryFilter", dbus.FlagNoReplyExpected, nil, map[string]any{})
	if err := call(ctx, a, "org.bluez.Adapter1.SetDiscoveryFilter", map[string]any{"Transport": "le"}).Err; err != nil {
		return err
	}
	var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	if err := call(ctx, bus.Object("org.bluez", "/"), "org.freedesktop.DBus.ObjectManager.GetManagedObjects").Store(&objs); err != nil {
		return err
	}
	for _, f := range st.start(objs) {
		fn(f)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Step 2: read the signals while BlueZ starts the discovery.
	reading, end := context.WithCancel(ctx)
	defer end()
	started := make(chan error, 1)
	go func() {
		err := startDiscovery(reading, a)
		started <- err
		if err != nil {
			end()
		}
	}()
	err = st.report(reading, ch, fn)
	end()
	// Step 3: stop a discovery that started.
	if startErr := <-started; startErr != nil {
		return cmp.Or(err, startErr)
	}
	_ = call(context.Background(), a, "org.bluez.Adapter1.StopDiscovery")
	return err
}

// report calls fn for each signal that gives a report. It gives nil when ctx ends.
func (st *scanState) report(ctx context.Context, ch <-chan *dbus.Signal, fn func(Found)) error {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return nil
		case s, open := <-ch:
			if !open {
				return errors.New("the D-Bus connection closed")
			}
			f, ok, err := st.handle(s)
			if err != nil {
				return err
			}
			if ok {
				fn(f)
			}
		}
	}
	return nil
}

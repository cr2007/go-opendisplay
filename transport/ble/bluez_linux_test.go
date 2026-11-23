package ble

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestDropped(t *testing.T) {
	const path = dbus.ObjectPath("/org/bluez/hci0/dev_00_11_22_33_44_55")
	sig := func(p dbus.ObjectPath, name, iface string, changes map[string]dbus.Variant) *dbus.Signal {
		return &dbus.Signal{Path: p, Name: name, Body: []any{iface, changes, []string{}}}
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
		{"short body", &dbus.Signal{Path: path, Name: pc, Body: []any{"org.bluez.Device1"}}, false},
		{"nil", nil, false},
	} {
		if got := dropped(tc.s, path); got != tc.want {
			t.Errorf("%s: dropped = %v, want %v", tc.name, got, tc.want)
		}
	}
}
